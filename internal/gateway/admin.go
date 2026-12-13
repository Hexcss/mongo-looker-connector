package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// OpenAdmin starts the protected console and reporting API, even for a new deployment
// that has yet to create its first MongoDB connection.
func OpenAdmin(raw, version, revision string, store catalog, verify func(context.Context, string) bool, ui http.Handler) (*Server, error) {
	if raw == "" {
		raw = "[]"
	}
	s, err := open(raw, version, revision, true)
	if err != nil {
		return nil, err
	}
	s.EnableAdmin(store, verify, ui)
	return s, nil
}
func (s *Server) EnableAdmin(store catalog, verify func(context.Context, string) bool, ui http.Handler) {
	s.admin = &administration{store: store, verify: verify}
	s.enableWorkspace()
	s.enableMCPAdministration()
	s.mux.HandleFunc("GET /api/v1/admin/me", s.accountInfo)
	s.mux.HandleFunc("GET /api/v1/admin/audit", s.auditHistory)
	s.mux.HandleFunc("PUT /api/v1/admin/audit", s.audited("audit.retention", s.setAuditRetention))
	s.mux.HandleFunc("GET /api/v1/admin/readiness", s.readiness)
	s.mux.HandleFunc("POST /api/v1/admin/connections/{id}/test", s.testConnection)
	s.mux.Handle("GET /admin/", http.StripPrefix("/admin", ui))
	s.mux.HandleFunc("GET /api/v1/admin/connections", s.adminConnections)
	s.mux.HandleFunc("POST /api/v1/admin/connections", s.audited("connection.create", s.saveConnection))
	s.mux.HandleFunc("PUT /api/v1/admin/connections/{id}", s.audited("connection.update", s.saveConnection))
	s.mux.HandleFunc("DELETE /api/v1/admin/connections/{id}", s.audited("connection.delete", s.deleteConnection))
	s.mux.HandleFunc("POST /api/v1/admin/preview", s.report)
	s.mux.HandleFunc("POST /api/v1/admin/impact", s.changeImpact)
	s.mux.HandleFunc("GET /api/v1/admin/datasets", s.adminDatasets)
	s.mux.HandleFunc("POST /api/v1/admin/datasets", s.audited("dataset.create", s.saveDataset))
	s.mux.HandleFunc("POST /api/v1/admin/datasets/validate", s.validatePublication)
	s.mux.HandleFunc("PUT /api/v1/admin/datasets/{id}", s.audited("dataset.update", s.saveDataset))
	s.mux.HandleFunc("DELETE /api/v1/admin/datasets/{id}", s.audited("dataset.delete", s.deleteDataset))
	s.mux.HandleFunc("GET /api/v1/admin/tokens", s.adminTokens)
	s.mux.HandleFunc("POST /api/v1/admin/tokens", s.audited("reporting.issue", s.issueToken))
	s.mux.HandleFunc("PUT /api/v1/admin/tokens/{id}", s.audited("reporting.expiry", s.setReportingTokenExpiry))
	s.mux.HandleFunc("POST /api/v1/admin/tokens/{id}/rotate", s.audited("reporting.rotate", s.rotateReportingToken))
	s.mux.HandleFunc("DELETE /api/v1/admin/tokens/{id}", s.audited("reporting.revoke", func(w http.ResponseWriter, r *http.Request) {
		if err := store.Revoke(r.Context(), r.PathValue("id")); err != nil {
			controlError(w, err)
			return
		}
		auditSuccess(r, r.PathValue("id"), "")
		w.WriteHeader(http.StatusNoContent)
	}))
}

type connectionInfo struct {
	GrantRevision string              `json:"grantRevision,omitempty"`
	ID            string              `json:"id"`
	Databases     map[string][]string `json:"databases"`
	Revision      string              `json:"revision"`
	Managed       bool                `json:"managed"`
}

func (s *Server) info(c control.Connection) connectionInfo {
	_, bootstrap := s.connections[c.ID]
	return connectionInfo{ID: c.ID, Databases: c.Databases, Revision: c.Revision, Managed: !bootstrap}
}
func (s *Server) adminConnections(w http.ResponseWriter, r *http.Request) {
	records, err := s.records(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	items := make([]connectionInfo, 0, len(records))
	for _, c := range records {
		info := s.info(c)
		if currentAccount(r).Role == control.RoleOwner {
			info.GrantRevision = sourceGrantRevision(c)
		}
		items = append(items, info)
	}
	reply(w, 200, map[string]any{"connections": items})
}

func adminBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		fail(w, 415, "unsupported_media_type", "Use application/json.")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, requestLimit))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		err = dec.Decode(new(any))
		if err == io.EOF {
			return true
		}
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		fail(w, 413, "limit_exceeded", "Request exceeds the size limit.")
	} else {
		invalidRequest(w)
	}
	return false
}

// Only accept network driver settings. Managed URIs cannot select local files,
// weaken TLS, or direct cloud workload credentials to arbitrary hosts.
func validManagedURI(raw string) bool {
	if len(raw) > 8192 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !(u.Scheme == "mongodb" || u.Scheme == "mongodb+srv") || u.Host == "" || u.Fragment != "" || strings.ContainsAny(u.Host, "/\\@") {
		return false
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	opts := map[string]string{}
	for k, v := range params {
		k = strings.ToLower(k)
		if _, exists := opts[k]; exists || len(v) != 1 {
			return false
		}
		switch k {
		case "tls", "authsource", "authmechanism", "authmechanismproperties", "replicaset", "loadbalanced", "retrywrites", "retryreads", "readpreference", "appname", "directconnection", "connecttimeoutms", "serverselectiontimeoutms", "timeoutms":
			opts[k] = v[0]
		default:
			return false
		}
	}
	if opts["tls"] != "true" && !(u.Scheme == "mongodb+srv" && opts["tls"] == "") {
		return false
	}
	// Validate driver options before replacing a working credential. Parse SRV
	// option values as a seed URI so saving a connection does not require DNS.
	validationURI := raw
	if u.Scheme == "mongodb+srv" {
		if strings.ContainsAny(u.Host, ",:[]") || strings.EqualFold(opts["directconnection"], "true") {
			return false
		}
		validationURI = "mongodb://" + strings.TrimPrefix(raw, "mongodb+srv://")
	}
	if err := options.Client().ApplyURI(validationURI).Validate(); err != nil {
		return false
	}
	switch opts["authmechanism"] {
	case "MONGODB-OIDC":
		return u.Scheme == "mongodb" && u.User == nil && !strings.Contains(u.Host, ",") && strings.HasSuffix(strings.ToLower(u.Hostname()), ".firestore.goog") && u.Port() == "443" && opts["authmechanismproperties"] == "ENVIRONMENT:gcp,TOKEN_RESOURCE:FIRESTORE" && opts["loadbalanced"] == "true" && opts["retrywrites"] == "false"
	case "", "SCRAM-SHA-1", "SCRAM-SHA-256":
		return opts["authmechanismproperties"] == ""
	default:
		return false
	}
}

func (s *Server) saveConnection(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID        string              `json:"id"`
		Databases map[string][]string `json:"databases"`
		URI       string              `json:"uri"`
		Revision  string              `json:"revision"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	create := r.Method == http.MethodPost
	if !create {
		id := r.PathValue("id")
		if in.ID != "" && in.ID != id {
			invalidRequest(w)
			return
		}
		in.ID = id
	}
	if !connectionID.MatchString(in.ID) || (create && (in.URI == "" || in.Revision != "")) || (!create && in.Revision == "") || (in.URI != "" && !validManagedURI(in.URI)) {
		invalidRequest(w)
		return
	}
	cfg := connectionConfig{ID: in.ID, URIEnv: "URI", Databases: in.Databases}
	if cfg.validate() != nil {
		invalidRequest(w)
		return
	}
	if _, exists := s.connections[in.ID]; exists {
		controlError(w, control.ErrConflict)
		return
	}
	c, err := s.admin.store.SaveConnection(r.Context(), in.ID, in.Databases, in.URI, in.Revision)
	if err != nil {
		controlError(w, err)
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	} else {
		s.managed.invalidate(in.ID, in.Revision)
	}
	auditSuccess(r, c.ID, c.Revision)
	reply(w, status, s.info(c))
}
func (s *Server) deleteConnection(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string `json:"revision"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.Revision == "" || !connectionID.MatchString(id) {
		invalidRequest(w)
		return
	}
	if _, exists := s.connections[id]; exists {
		controlError(w, control.ErrConflict)
		return
	}
	if err := s.admin.store.DeleteConnection(r.Context(), id, in.Revision); err != nil {
		controlError(w, err)
		return
	}
	s.managed.invalidate(id, in.Revision)
	auditSuccess(r, id, in.Revision)
	w.WriteHeader(204)
}

type scope struct {
	GrantRevision string   `json:"grantRevision,omitempty"`
	ConnectionID  string   `json:"connectionId,omitempty"`
	Database      string   `json:"database,omitempty"`
	Collection    string   `json:"collection,omitempty"`
	DatasetID     string   `json:"datasetId,omitempty"`
	Fields        []string `json:"fields,omitempty"`
}
type tokenInfo struct {
	Replaces     string     `json:"replaces,omitempty"`
	StaleGrants  []scope    `json:"staleGrants,omitempty"`
	Approval     string     `json:"approval,omitempty"`
	AllowDrafts  bool       `json:"allowDrafts,omitempty"`
	AllowPublish bool       `json:"allowPublish,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	Grants       []scope    `json:"grants"`
	CreatedAt    time.Time  `json:"createdAt"`
	Revoked      bool       `json:"revoked"`
}

func publicToken(t control.Token) tokenInfo {
	grants := make([]scope, 0, len(t.Grants))
	for _, g := range t.Grants {
		if g.ConnectionID == control.DatasetConnection {
			grants = append(grants, scope{DatasetID: g.Collection, Fields: g.Fields})
		} else {
			grants = append(grants, scope{ConnectionID: g.ConnectionID, Database: g.Database, Collection: g.Collection})
		}
	}
	return tokenInfo{Replaces: t.Replaces, AllowDrafts: t.AllowDrafts, AllowPublish: t.AllowPublish, ID: t.ID, Label: t.Label, Grants: grants, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, Revoked: t.Revoked}
}
func (s *Server) adminTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.admin.store.Tokens(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	s.listTokenGrants(w, r, tokens, reportingInfo)
}

func (s *Server) listTokenGrants(w http.ResponseWriter, r *http.Request, tokens []control.Token, describe func(control.Token, map[string]control.Connection, map[string]control.Dataset) tokenInfo) {
	sources, datasets, err := s.grantInventory(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	items := make([]tokenInfo, 0, len(tokens))
	now := time.Now()
	for _, t := range tokens {
		if t.Active(now) {
			items = append(items, describe(t, sources, datasets))
		} else {
			items = append(items, publicToken(t))
		}
	}
	reply(w, 200, map[string]any{"tokens": items})
}
func (s *Server) issueToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Label     string     `json:"label"`
		Grants    []scope    `json:"grants"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	grants, err := s.tokenGrants(r.Context(), in.Label, in.Grants)
	if err != nil {
		grantError(w, err)
		return
	}
	s.createReportingToken(w, r, in.Label, grants, in.ExpiresAt, "")
}

func grantError(w http.ResponseWriter, err error) {
	if errors.Is(err, control.ErrConflict) || errors.Is(err, control.ErrNotFound) {
		fail(w, http.StatusConflict, "approval_required", "A selected source or dataset changed. Refresh the page and review access before issuing a key.")
		return
	}
	controlError(w, err)
}

func (s *Server) tokenGrants(ctx context.Context, label string, scopes []scope) ([]control.Grant, error) {
	if strings.TrimSpace(label) == "" || len(label) > 120 || len(scopes) == 0 || len(scopes) > 128 {
		return nil, control.ErrInvalid
	}
	grants := make([]control.Grant, 0, len(scopes))
	records := map[string]control.Connection{}
	for _, g := range scopes {
		if g.DatasetID != "" {
			grant, err := s.datasetGrant(ctx, g)
			if err != nil {
				return nil, err
			}
			grants = append(grants, grant)
			continue
		}
		if g.Fields != nil || !connectionID.MatchString(g.ConnectionID) {
			return nil, control.ErrInvalid
		}
		c, ok := records[g.ConnectionID]
		if !ok {
			var err error
			c, err = s.record(ctx, g.ConnectionID)
			if err != nil {
				return nil, err
			}
			records[c.ID] = c
		}
		if g.GrantRevision == "" || g.GrantRevision != sourceGrantRevision(c) {
			return nil, control.ErrConflict
		}
		if !slices.Contains(c.Databases[g.Database], g.Collection) {
			return nil, control.ErrInvalid
		}
		grants = append(grants, control.Grant{ConnectionID: c.ID, Generation: c.Generation, Database: g.Database, Collection: g.Collection})
	}
	return grants, nil
}
