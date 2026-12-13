package gateway

import (
	"cmp"
	"net/http"
	"os"
	"strconv"
	"time"
)

func (s *Server) enableMCPAdministration() {
	s.mux.HandleFunc("GET /api/v1/admin/mcp", s.mcpSettings)
	s.mux.HandleFunc("PUT /api/v1/admin/mcp", s.audited("mcp.update", s.mcpSettings))
	s.mux.HandleFunc("GET /api/v1/admin/mcp/tokens", s.mcpTokens)
	s.mux.HandleFunc("POST /api/v1/admin/mcp/tokens", s.audited("mcp.issue", s.issueMCPToken))
	s.mux.HandleFunc("PUT /api/v1/admin/mcp/tokens/{id}", s.audited("mcp.expiry", s.setMCPTokenExpiry))
	s.mux.HandleFunc("DELETE /api/v1/admin/mcp/tokens/{id}", s.audited("mcp.revoke", func(w http.ResponseWriter, r *http.Request) {
		if err := s.admin.store.RevokeMCPToken(r.Context(), r.PathValue("id")); err != nil {
			controlError(w, err)
			return
		}
		auditSuccess(r, r.PathValue("id"), "")
		w.WriteHeader(http.StatusNoContent)
	}))
}

func (s *Server) mcpSettings(w http.ResponseWriter, r *http.Request) {
	var enabled bool
	var err error
	if r.Method == http.MethodPut {
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !adminBody(w, r, &body) {
			return
		}
		if body.Enabled == nil {
			invalidRequest(w)
			return
		}
		enabled = *body.Enabled
		err = s.admin.store.SetMCPEnabled(r.Context(), enabled)
	} else {
		enabled, err = s.admin.store.MCPEnabled(r.Context())
	}
	if err != nil {
		controlError(w, err)
		return
	}
	if r.Method == http.MethodPut {
		auditSuccess(r, "mcp", strconv.FormatBool(enabled))
	}
	result := map[string]any{"enabled": enabled}
	if origin := cmp.Or(os.Getenv("MLC_MCP_ORIGIN"), os.Getenv("MLC_LOOKER_GATEWAY_ORIGIN")); gatewayOrigin.MatchString(origin) {
		result["endpoint"] = origin + "/mcp"
	}
	reply(w, http.StatusOK, result)
}

func (s *Server) mcpTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.admin.store.MCPTokens(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	items := make([]tokenInfo, 0, len(tokens))
	for _, t := range tokens {
		items = append(items, publicToken(t))
	}
	reply(w, http.StatusOK, map[string]any{"tokens": items})
}

func (s *Server) issueMCPToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label        string    `json:"label"`
		AllowDrafts  bool      `json:"allowDrafts"`
		AllowPublish bool      `json:"allowPublish"`
		Grants       []scope   `json:"grants"`
		ExpiresAt    time.Time `json:"expiresAt"`
	}
	if !adminBody(w, r, &body) {
		return
	}
	grants, err := s.tokenGrants(r.Context(), body.Label, body.Grants)
	if err != nil {
		controlError(w, err)
		return
	}
	token, secret, err := s.admin.store.IssueMCPToken(r.Context(), body.Label, grants, body.ExpiresAt, body.AllowDrafts, body.AllowPublish)
	if err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, token.ID, "")
	reply(w, http.StatusCreated, map[string]any{"token": publicToken(token), "secret": secret})
}

func (s *Server) setMCPTokenExpiry(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if !adminBody(w, r, &body) {
		return
	}
	if err := s.admin.store.SetMCPTokenExpiry(r.Context(), r.PathValue("id"), body.ExpiresAt); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, r.PathValue("id"), "")
	w.WriteHeader(http.StatusNoContent)
}
