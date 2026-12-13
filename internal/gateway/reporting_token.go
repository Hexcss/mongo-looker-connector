package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

// Only disclose the digest. Static generations derive from credentials and
// their namespace lists can change independently. JSON sorts the map keys.
func sourceGrantRevision(c control.Connection) string {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	_ = enc.Encode([3]string{c.ID, c.Generation, c.Revision})
	_ = enc.Encode(c.Databases)
	return hex.EncodeToString(hash.Sum(nil))
}

func datasetGrantRevision(c control.Connection, d control.Dataset) string {
	if c.ID == "" || d.SourceGeneration != c.Generation {
		return ""
	}
	hash := sha256.New()
	_ = json.NewEncoder(hash).Encode([3]string{d.ID, d.Revision, sourceGrantRevision(c)})
	return hex.EncodeToString(hash.Sum(nil))
}

// grantCurrent mirrors live namespace and generation checks without loading
// credentials or issuing one catalog query per token in the inventory.
func grantCurrent(g control.Grant, sources map[string]control.Connection, datasets map[string]control.Dataset) bool {
	if g.ConnectionID != control.DatasetConnection {
		c, ok := sources[g.ConnectionID]
		return ok && c.Generation == g.Generation && slices.Contains(c.Databases[g.Database], g.Collection)
	}
	d, ok := datasets[g.Collection]
	if !ok || g.Database != control.DatasetDatabase || d.Revision != g.Generation || len(g.Fields) == 0 {
		return false
	}
	c, ok := sources[d.ConnectionID]
	return ok && c.Generation == d.SourceGeneration && authorizePipeline(c.Databases, d.Database, d.Collection, d.Pipeline) == nil &&
		engine.ValidateDatasetQuery(d.Fields, g.Fields, nil, nil) == nil
}

func (s *Server) grantSources(ctx context.Context) (map[string]control.Connection, error) {
	records, err := s.records(ctx)
	if err != nil {
		return nil, err
	}
	sources := make(map[string]control.Connection, len(records))
	for _, c := range records {
		sources[c.ID] = c
	}
	return sources, nil
}

func (s *Server) grantInventory(ctx context.Context) (map[string]control.Connection, map[string]control.Dataset, error) {
	sources, err := s.grantSources(ctx)
	if err != nil {
		return nil, nil, err
	}
	definitions, err := s.admin.store.Datasets(ctx)
	if err != nil {
		return nil, nil, err
	}
	datasets := make(map[string]control.Dataset, len(definitions))
	for _, d := range definitions {
		datasets[d.ID] = d
	}
	return sources, datasets, nil
}

func scopedInfo(t control.Token, sources map[string]control.Connection, datasets map[string]control.Dataset) tokenInfo {
	info := publicToken(t)
	for i, g := range t.Grants {
		if !grantCurrent(g, sources, datasets) {
			info.StaleGrants = append(info.StaleGrants, info.Grants[i])
		}
	}
	return info
}

func reportingInfo(t control.Token, sources map[string]control.Connection, datasets map[string]control.Dataset) tokenInfo {
	info := scopedInfo(t, sources, datasets)
	if len(info.StaleGrants) > 0 {
		// Approval binds the review to this key and the exact definitions it
		// referenced. A second publication requires a new review, even when
		// all field names still exist.
		hash := sha256.New()
		enc := json.NewEncoder(hash)
		_ = enc.Encode(t.ID)
		// Static allowlists can change independently of the URI generation.
		_ = enc.Encode(info.StaleGrants)
		for _, g := range t.Grants {
			c := sources[g.ConnectionID]
			if g.ConnectionID == control.DatasetConnection {
				d := datasets[g.Collection]
				_ = enc.Encode(d.Revision)
				c = sources[d.ConnectionID]
			}
			_ = enc.Encode(sourceGrantRevision(c))
		}
		info.Approval = hex.EncodeToString(hash.Sum(nil))
	}
	return info
}

func (s *Server) setReportingTokenExpiry(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	if err := s.admin.store.SetReportingTokenExpiry(r.Context(), r.PathValue("id"), in.ExpiresAt); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, r.PathValue("id"), "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateReportingToken(w http.ResponseWriter, r *http.Request) {
	var in *struct {
		Label     string     `json:"label"`
		ExpiresAt *time.Time `json:"expiresAt"`
		Grants    []scope    `json:"grants"`
		Approval  string     `json:"approval"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	if in == nil {
		invalidRequest(w)
		return
	}
	ctx := r.Context()
	old, err := s.admin.store.GetReportingToken(ctx, r.PathValue("id"))
	if err != nil {
		controlError(w, err)
		return
	}
	if !old.Active(time.Now()) {
		fail(w, 409, "inactive_token", "Issue a new key. Expired and revoked keys cannot be rotated.")
		return
	}
	if in.Label == "" {
		in.Label = old.Label
	}
	if strings.TrimSpace(in.Label) == "" || len(in.Label) > 120 {
		invalidRequest(w)
		return
	}
	sources, datasets, err := s.grantInventory(ctx)
	if err != nil {
		controlError(w, err)
		return
	}
	info := reportingInfo(old, sources, datasets)
	if in.Approval != info.Approval || (len(info.StaleGrants) > 0 && len(in.Grants) == 0) {
		fail(w, 409, "approval_required", "Review the changed grants and approve the replacement scope.")
		return
	}
	grants := old.Grants
	if in.Grants != nil {
		// Rotation approves the inventory as a whole. Pin each selected grant
		// to that snapshot before re-reading the live catalog for issuance.
		for i, g := range in.Grants {
			if g.DatasetID != "" {
				d := datasets[g.DatasetID]
				in.Grants[i].GrantRevision = datasetGrantRevision(sources[d.ConnectionID], d)
			} else {
				in.Grants[i].GrantRevision = sourceGrantRevision(sources[g.ConnectionID])
			}
		}
		grants, err = s.tokenGrants(ctx, in.Label, in.Grants)
		if err != nil {
			grantError(w, err)
			return
		}
		if !old.Covers(grants) {
			fail(w, 400, "scope_expansion", "A replacement can only keep or narrow the previous grants.")
			return
		}
		// tokenGrants pins the live revisions. Reject a newer revision if the
		// catalog changed between the review check and resolving the grants.
		for _, g := range grants {
			if !grantCurrent(g, sources, datasets) {
				controlError(w, control.ErrConflict)
				return
			}
		}
	}
	s.createReportingToken(w, r, in.Label, grants, in.ExpiresAt, old.ID)
}

func (s *Server) createReportingToken(w http.ResponseWriter, r *http.Request, label string, grants []control.Grant, expiry *time.Time, replaces string) {
	t, secret, err := s.admin.store.IssueReportingToken(r.Context(), label, grants, expiry, replaces)
	if err != nil {
		controlError(w, err)
		return
	}
	if replaces != "" {
		auditSuccess(r, replaces, t.ID)
	} else {
		auditSuccess(r, t.ID, "")
	}
	reply(w, http.StatusCreated, map[string]any{"token": publicToken(t), "secret": secret})
}
