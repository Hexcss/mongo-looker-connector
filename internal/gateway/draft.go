package gateway

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
)

type queryDraftCatalog interface {
	SaveQueryDraft(context.Context, control.QueryDraft) error
	GetQueryDraft(context.Context, string) (control.QueryDraft, error)
	QueryDrafts(context.Context) ([]control.QueryDraft, error)
	DeleteQueryDraft(context.Context, string) error
}

var draftID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *Server) createMCPDraft(w http.ResponseWriter, r *http.Request) {
	token := reportToken(r)
	if token == nil || !token.MCP || !token.AllowDrafts {
		fail(w, 403, "forbidden", "This credential cannot save query drafts.")
		return
	}
	var in struct {
		Name         string          `json:"name"`
		ConnectionID string          `json:"connectionId"`
		Database     string          `json:"database"`
		Collection   string          `json:"collection"`
		Pipeline     json.RawMessage `json:"pipeline"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	if !validName(in.Name) || len(in.Name) > 128 || !connectionID.MatchString(in.ConnectionID) || !validName(in.Database) || !validName(in.Collection) || len(in.Pipeline) == 0 || in.Pipeline[0] != '[' {
		invalidRequest(w)
		return
	}
	source, err := s.record(r.Context(), in.ConnectionID)
	if err == nil {
		err = authorizePipeline(allowedDatabases(source, token), in.Database, in.Collection, in.Pipeline)
	}
	if err != nil {
		controlError(w, err)
		return
	}
	// Include the exact pipeline text: compound MongoDB sort key order matters.
	payload, _ := json.Marshal([]string{token.ID, source.Generation, in.Name, in.ConnectionID, in.Database, in.Collection, string(in.Pipeline)})
	digest := sha256.Sum256(payload)
	id := hex.EncodeToString(digest[:])
	d := control.QueryDraft{ID: id, Name: in.Name, ConnectionID: in.ConnectionID, Database: in.Database, Collection: in.Collection, PipelineText: string(in.Pipeline), SourceGeneration: source.Generation, CreatorID: token.ID}
	if err := s.admin.store.SaveQueryDraft(r.Context(), d); err != nil {
		if errors.Is(err, control.ErrDraftQuota) {
			fail(w, http.StatusTooManyRequests, "draft_quota", "The agent key or workspace has reached its draft limit. Discard a draft or wait for one to expire.")
			return
		}
		controlError(w, err)
		return
	}
	auditSuccess(r, id, "")
	path := "/admin/#workspace?draft=" + id
	if origin := cmp.Or(os.Getenv("MLC_ADMIN_ORIGIN"), os.Getenv("MLC_LOOKER_GATEWAY_ORIGIN")); gatewayOrigin.MatchString(origin) {
		path = origin + path
	}
	reply(w, 201, map[string]string{"id": id, "reviewUrl": path})
}

func (s *Server) enableQueryDrafts() {
	const base = "/api/v1/admin/workspace/drafts"
	s.mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		drafts, err := s.admin.store.QueryDrafts(r.Context())
		if err != nil {
			controlError(w, err)
			return
		}
		reply(w, 200, map[string]any{"drafts": drafts})
	})
	s.mux.HandleFunc("GET "+base+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !draftID.MatchString(id) {
			invalidRequest(w)
			return
		}
		d, err := s.admin.store.GetQueryDraft(r.Context(), id)
		if err != nil {
			controlError(w, err)
			return
		}
		source, err := s.record(r.Context(), d.ConnectionID)
		if err == nil && source.Generation != d.SourceGeneration {
			err = control.ErrConflict
		}
		if err == nil {
			err = authorizePipeline(source.Databases, d.Database, d.Collection, json.RawMessage(d.PipelineText))
		}
		if err != nil {
			controlError(w, err)
			return
		}
		reply(w, 200, d)
	})
	s.mux.HandleFunc("DELETE "+base+"/{id}", s.audited("draft.delete", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !draftID.MatchString(id) {
			invalidRequest(w)
			return
		}
		if err := s.admin.store.DeleteQueryDraft(r.Context(), id); err != nil {
			controlError(w, err)
			return
		}
		auditSuccess(r, id, "")
		w.WriteHeader(204)
	}))
}
