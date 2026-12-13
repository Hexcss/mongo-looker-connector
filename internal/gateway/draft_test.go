package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
)

type memoryDraftCatalog struct {
	testCatalog
	drafts  map[string]control.QueryDraft
	saveErr error
}

func (c *memoryDraftCatalog) SaveQueryDraft(_ context.Context, d control.QueryDraft) error {
	if c.saveErr != nil {
		return c.saveErr
	}
	c.drafts[d.ID] = d
	return nil
}
func (c *memoryDraftCatalog) GetQueryDraft(_ context.Context, id string) (control.QueryDraft, error) {
	d, ok := c.drafts[id]
	if !ok {
		return d, control.ErrNotFound
	}
	return d, nil
}

func TestAgentDraftReview(t *testing.T) {
	t.Setenv("MLC_LOOKER_GATEWAY_ORIGIN", "https://gateway.example")
	t.Setenv("MLC_ADMIN_ORIGIN", "")
	s := Server{mux: http.NewServeMux(), connections: map[string]connection{"demo": {generation: "one", databases: map[string][]string{"sales": {"orders", "customers"}}}}}
	c := &memoryDraftCatalog{drafts: map[string]control.QueryDraft{}}
	s.EnableAdmin(c, func(context.Context, string) bool { return true }, http.NotFoundHandler())
	token := control.Token{ID: "key", MCP: true, AllowDrafts: true, Grants: []control.Grant{{ConnectionID: "demo", Database: "sales", Collection: "orders", Generation: "one"}}}
	const pipeline = `[{"$sort":{"z":1,"a":-1}},{"$limit":1}]`
	save := func(token control.Token, pipeline string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"name":"Largest orders","connectionId":"demo","database":"sales","collection":"orders","pipeline":`+pipeline+"}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.createMCPDraft(w, r.WithContext(context.WithValue(r.Context(), tokenContextKey{}, &token)))
		if w.Code != status {
			t.Fatalf("save: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	denied := token
	denied.MCP = false
	save(denied, pipeline, 403)
	denied = token
	denied.AllowDrafts = false
	save(denied, pipeline, 403)
	save(token, `[{"$lookup":{"from":"customers","localField":"customer","foreignField":"_id","as":"customer"}}]`, 404)
	var draft struct {
		ID        string
		ReviewURL string `json:"reviewUrl"`
	}
	first := save(token, pipeline, 201)
	var response map[string]string
	if err := json.Unmarshal([]byte(first), &response); err != nil || len(response) != 2 || response["id"] == "" || response["reviewUrl"] == "" {
		t.Fatal("expected only the draft ID and review URL", err)
	}
	if err := json.Unmarshal([]byte(first), &draft); err != nil {
		t.Fatal(err)
	}
	if retry := save(token, pipeline, 201); retry != first {
		t.Fatal("draft retry changed response")
	}
	if len(c.drafts) != 1 || draft.ReviewURL != "https://gateway.example/admin/#workspace?draft="+draft.ID || c.drafts[draft.ID].PipelineText != pipeline || c.drafts[draft.ID].CreatorID != token.ID {
		t.Fatal("draft retry, pipeline order or review URL changed")
	}
	t.Setenv("MLC_ADMIN_ORIGIN", "https://admin.example")
	if err := json.Unmarshal([]byte(save(token, pipeline, 201)), &draft); err != nil || draft.ReviewURL != "https://admin.example/admin/#workspace?draft="+draft.ID {
		t.Fatal("draft link must use the admin origin in split deployments")
	}
	c.saveErr = control.ErrDraftQuota
	if body := save(token, pipeline, 429); !strings.Contains(body, "draft_quota") {
		t.Fatal("missing actionable quota error", body)
	}
	path := "/api/v1/admin/workspace/drafts/" + draft.ID
	get := httptest.NewRequest("GET", path, nil)
	if !consoleAccess(control.Account{Role: control.RoleEditor}, get) || consoleAccess(control.Account{Role: control.RoleViewer}, get) {
		t.Fatal("unexpected review role")
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, get)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	source := s.connections["demo"]
	source.generation = "rotated"
	s.connections["demo"] = source
	w = httptest.NewRecorder()
	s.mux.ServeHTTP(w, get)
	if w.Code != 409 {
		t.Fatalf("reopened stale draft: %d", w.Code)
	}
}
