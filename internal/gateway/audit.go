package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
)

type auditContextKey struct{}

// audited runs after authentication and route authorization, including for
// in-process MCP calls. Persist the attempt before executing a mutation. Do
// not read bodies, path variables, headers from the caller or error text.
func (s *Server) audited(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := currentAccount(r)
		actor := a.ID
		if key := reportToken(r); key != nil && key.MCP {
			actor = key.ID
		} else if a.Operator {
			actor = "operator"
		}
		e := control.AuditEvent{
			ActorID: actor, Action: action, Time: time.Now().UTC(),
			RequestID: w.Header().Get(diagnostic.RequestID),
		}
		if err := s.admin.store.BeginAudit(r.Context(), e); err != nil {
			fail(w, http.StatusServiceUnavailable, "audit_unavailable", "The change could not be recorded. Try again shortly.")
			return
		}
		e.Outcome = "failure"
		next(w, r.WithContext(context.WithValue(r.Context(), auditContextKey{}, &e)))

		// A client disconnect cannot cancel completion after a successful
		// change. An outage here leaves the durable attempt marked pending.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		if err := s.admin.store.FinishAudit(ctx, e); err != nil {
			slog.Error("Audit completion failed", "service", "gateway", "request_id", e.RequestID, "error_code", "audit_incomplete")
		}
	}
}

// Call only after a successful catalog operation with validated resource IDs.
// For unversioned operations, the gateway request ID identifies this change.
func auditSuccess(r *http.Request, resourceID, revision string) {
	if e, ok := r.Context().Value(auditContextKey{}).(*control.AuditEvent); ok {
		if revision == "" {
			revision = e.RequestID
		}
		e.ResourceID, e.Revision, e.Outcome = resourceID, revision, "success"
	}
}

func (s *Server) auditHistory(w http.ResponseWriter, r *http.Request) {
	history, err := s.admin.store.AuditHistory(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	reply(w, http.StatusOK, history)
}

func (s *Server) setAuditRetention(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RetentionDays int `json:"retentionDays"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	if err := s.admin.store.SetAuditRetention(r.Context(), in.RetentionDays); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, "auditRetention", strconv.Itoa(in.RetentionDays))
	w.WriteHeader(http.StatusNoContent)
}
