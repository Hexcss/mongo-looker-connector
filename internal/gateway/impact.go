package gateway

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

type changeRequest struct {
	Dataset    *control.Dataset `json:"dataset"`
	Connection *struct {
		ID               string              `json:"id"`
		Revision         string              `json:"revision"`
		Databases        map[string][]string `json:"databases"`
		RotateCredential bool                `json:"rotateCredential"`
	} `json:"connection"`
	Delete bool `json:"delete"`
}

type datasetChange struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Sources []string `json:"sources"`
}
type fieldChange struct {
	Name   string `json:"name"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}
type grantChange struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Target    string `json:"target"`
	Status    string `json:"status"`
	Partial   bool   `json:"partial"`
	TokenID   string `json:"tokenId"`
	RawAccess bool   `json:"rawAccess,omitempty"`
}
type impact struct {
	Datasets []datasetChange `json:"datasets"`
	Fields   []fieldChange   `json:"fields"`
	Grants   []grantChange   `json:"grants"`
	Redacted bool            `json:"redacted"`
}

type namespaceKey [3]string

func (k namespaceKey) String() string { return strings.Join(k[:], "/") }

// Keep namespace identity separate from the human-readable list. A pipeline
// edit can move a dataset or remove a join, so include both sets of sources.
func (out *impact) dependency(id, status string, raw map[namespaceKey]bool, definitions ...control.Dataset) error {
	names := map[string]bool{}
	for _, d := range definitions {
		if d.ID == "" {
			continue
		}
		add := func(db, collection string) {
			k := namespaceKey{d.ConnectionID, db, collection}
			raw[k] = true
			names[k.String()] = true
		}
		add(d.Database, d.Collection)
		targets, err := engine.LookupTargets(d.Pipeline)
		if err != nil {
			return err
		}
		for _, target := range targets {
			add(cmp.Or(target.Database, d.Database), target.Collection)
		}
	}
	out.Datasets = append(out.Datasets, datasetChange{id, status, slices.Sorted(maps.Keys(names))})
	return nil
}

func (out *impact) diffFields(old, next []engine.Field) {
	fields := map[string]fieldChange{}
	for _, f := range old {
		fields[f.Name] = fieldChange{Name: f.Name, Before: f.Type}
	}
	for _, f := range next {
		fields[f.Name] = fieldChange{f.Name, fields[f.Name].Before, f.Type}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		f := fields[name]
		if f.Before != f.After {
			out.Fields = append(out.Fields, f)
		}
	}
}

type inventory struct {
	sources  map[string]control.Connection
	datasets map[string]control.Dataset
}

func sourceAvailable(c control.Connection, d control.Dataset) bool {
	return c.Generation == d.SourceGeneration && authorizePipeline(c.Databases, d.Database, d.Collection, d.Pipeline) == nil
}

// Simulate only the catalog changes. A generation outside the persisted ID
// grammar makes every previous revision stale even if its fields are identical.
func (out *impact) simulate(in changeRequest, next inventory, raw map[namespaceKey]bool) error {
	if d := in.Dataset; d != nil {
		if !connectionID.MatchString(d.ID) {
			return control.ErrInvalid
		}
		old, exists := next.datasets[d.ID]
		if old.Revision != d.Revision || (in.Delete && !exists) {
			return control.ErrConflict
		}
		if in.Delete {
			delete(next.datasets, d.ID)
			out.diffFields(old.Fields, nil)
			return out.dependency(d.ID, "delete", raw, old)
		}
		if len(d.Pipeline) == 0 || d.Pipeline[0] != '[' {
			return control.ErrInvalid
		}
		if err := engine.ValidateDataset(d.Pipeline, d.Fields); err != nil {
			return err
		}
		source, ok := next.sources[d.ConnectionID]
		if !ok {
			return control.ErrNotFound
		}
		if err := authorizePipeline(source.Databases, d.Database, d.Collection, d.Pipeline); err != nil {
			return err
		}
		d.Revision, d.SourceGeneration = "(proposed)", source.Generation
		next.datasets[d.ID] = *d
		status := "new"
		if exists {
			status = "republish"
		}
		out.diffFields(old.Fields, d.Fields)
		return out.dependency(d.ID, status, raw, old, *d)
	}
	c := in.Connection
	old, exists := next.sources[c.ID]
	if !exists {
		return control.ErrNotFound
	}
	if c.Revision == "" || c.Revision != old.Revision {
		return control.ErrConflict
	}
	if in.Delete {
		delete(next.sources, c.ID)
	} else {
		cfg := connectionConfig{ID: c.ID, URIEnv: "URI", Databases: c.Databases}
		if cfg.validate() != nil {
			return control.ErrInvalid
		}
		updated := old
		updated.Databases = c.Databases
		if c.RotateCredential {
			updated.Generation = "(proposed)"
		}
		next.sources[c.ID] = updated
	}
	for _, id := range slices.Sorted(maps.Keys(next.datasets)) {
		d := next.datasets[id]
		if d.ConnectionID != c.ID {
			continue
		}
		before, after := sourceAvailable(old, d), sourceAvailable(next.sources[c.ID], d)
		status := "stale"
		switch {
		case before && after:
			continue
		case before:
			status = "unavailable"
		case after:
			status = "restored"
		}
		if err := out.dependency(id, status, raw, d); err != nil {
			return err
		}
	}
	return nil
}

func (out *impact) tokenChanges(kind string, t control.Token, old, next inventory, affected map[string]bool, raw map[namespaceKey]bool, connection string) {
	start, remaining := len(out.Grants), 0
	for _, g := range t.Grants {
		after := grantCurrent(g, next.sources, next.datasets)
		if after {
			remaining++
		}
		key := namespaceKey{g.ConnectionID, g.Database, g.Collection}
		target := key.String()
		if g.ConnectionID == control.DatasetConnection {
			if !affected[g.Collection] {
				continue
			}
			target = g.Collection
		} else if g.ConnectionID != connection && !raw[key] {
			continue
		}
		before := grantCurrent(g, old.sources, old.datasets)
		var status string
		switch {
		case before && !after:
			status = "invalidated"
		case !before && after:
			status = "restored"
		case !after:
			status = "stale"
		case raw[key]:
			status = "raw"
		default:
			continue
		}
		out.Grants = append(out.Grants, grantChange{Kind: kind, Label: t.Label, Target: target, Status: status, TokenID: t.ID, RawAccess: after && raw[key]})
	}
	if remaining > 0 && remaining < len(t.Grants) {
		for i := start; i < len(out.Grants); i++ {
			out.Grants[i].Partial = true
		}
	}
}

func (s *Server) changeImpact(w http.ResponseWriter, r *http.Request) {
	var in changeRequest
	if !adminBody(w, r, &in) {
		return
	}
	if (in.Connection == nil) == (in.Dataset == nil) {
		invalidRequest(w)
		return
	}
	out := impact{Datasets: []datasetChange{}, Fields: []fieldChange{}, Grants: []grantChange{}, Redacted: currentAccount(r).Role != control.RoleOwner}
	if out.Redacted && (in.Connection != nil || in.Delete) {
		fail(w, 403, "forbidden", "Only owners can review this change.")
		return
	}
	sources, datasets, err := s.grantInventory(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	old := inventory{sources, datasets}
	next := inventory{maps.Clone(sources), maps.Clone(datasets)}
	raw := map[namespaceKey]bool{}
	if err := out.simulate(in, next, raw); err != nil {
		controlError(w, err)
		return
	}
	if out.Redacted {
		reply(w, 200, out)
		return
	}
	affected := map[string]bool{}
	for _, change := range out.Datasets {
		affected[change.ID] = true
	}
	var connection string
	if in.Connection != nil {
		connection = in.Connection.ID
	}
	reporting, err := s.admin.store.Tokens(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	agents, err := s.admin.store.MCPTokens(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	now := time.Now()
	for _, group := range []struct {
		kind   string
		tokens []control.Token
	}{{"reporting", reporting}, {"mcp", agents}} {
		for _, t := range group.tokens {
			if t.Active(now) && (group.kind != "mcp" || t.ExpiresAt != nil) {
				out.tokenChanges(group.kind, t, old, next, affected, raw, connection)
			}
		}
	}
	reply(w, 200, out)
}
