package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
)

type mcpAdminFixture struct {
	datasetTestCatalog
	enabled bool
	issued  control.Token
}

func (f *mcpAdminFixture) MCPEnabled(context.Context) (bool, error) { return f.enabled, nil }
func (f *mcpAdminFixture) SetMCPEnabled(_ context.Context, enabled bool) error {
	f.enabled = enabled
	return nil
}
func (f *mcpAdminFixture) IssueMCPToken(_ context.Context, label string, grants []control.Grant, end time.Time, drafts, publish bool) (control.Token, string, error) {
	f.issued = control.Token{ID: "123", Label: label, Grants: grants, ExpiresAt: &end, AllowDrafts: drafts, AllowPublish: publish}
	return f.issued, "returned-only-on-creation", nil
}
func (f *mcpAdminFixture) MCPTokens(context.Context) ([]control.Token, error) {
	return []control.Token{f.issued}, nil
}

func TestMCPAdminSettingsAndGrants(t *testing.T) {
	t.Setenv("MLC_LOOKER_GATEWAY_ORIGIN", "https://gateway.example")
	t.Setenv("MLC_MCP_ORIGIN", "")
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=20")
	store := &mcpAdminFixture{}
	s, err := OpenAdmin(config, "dev", "test", store, func(_ context.Context, v string) bool { return v == "operator" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(t.Context())
	request := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/v1/admin/mcp"+path, strings.NewReader(body))
		r.Header.Set("X-MLC-Admin-Assertion", "operator")
		r.Header.Set("X-MLC-Request", "console")
		r.Header.Set("Content-Type", "application/json")
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	initial := request("GET", "", "", 200)
	if !strings.Contains(initial.Body.String(), `"enabled":false`) || !strings.Contains(initial.Body.String(), `"endpoint":"https://gateway.example/mcp"`) {
		t.Fatal("incorrect initial settings")
	}
	t.Setenv("MLC_MCP_ORIGIN", "https://public.example")
	if !strings.Contains(request("GET", "", "", 200).Body.String(), `"endpoint":"https://public.example/mcp"`) {
		t.Fatal("MCP origin must take priority in split deployments")
	}
	request("PUT", "", "{}", 400)
	request("PUT", "", `{"enabled":true}`, 200)
	if !store.enabled {
		t.Fatal("settings were not persisted")
	}
	c, err := s.record(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"label":"sales","allowPublish":true,"grants":[{"connectionId":"demo","database":"analytics","collection":"orders","grantRevision":"` + sourceGrantRevision(c) + `"}],"expiresAt":"2099-12-01T22:00:00Z"}`
	request("POST", "/tokens", strings.Replace(body, "orders", "unlisted", 1), 400)
	issued := request("POST", "/tokens", body, 201)
	var response struct {
		Token  tokenInfo
		Secret string
	}
	if err := json.Unmarshal(issued.Body.Bytes(), &response); err != nil || len(response.Token.Grants) != 1 || response.Secret != "returned-only-on-creation" ||
		response.Token.AllowDrafts || !response.Token.AllowPublish || response.Token.ExpiresAt == nil || store.issued.Grants[0].Generation != s.connections["demo"].generation {
		t.Fatal("incorrect scope conversion or one-time response", err)
	}
	list := request("GET", "/tokens", "", 200)
	if strings.Contains(list.Body.String(), "secret") || strings.Contains(list.Body.String(), "generation") {
		t.Fatal("listed internal credential material")
	}
	checkStale := func(want int) {
		t.Helper()
		var result struct{ Tokens []tokenInfo }
		if err := json.Unmarshal(request("GET", "/tokens", "", 200).Body.Bytes(), &result); err != nil || len(result.Tokens) != 1 {
			t.Fatal("invalid inventory", err)
		}
		key := result.Tokens[0]
		if len(key.StaleGrants) != want || key.Approval != "" || key.Revoked != store.issued.Revoked {
			t.Fatalf("expected %d stale MCP grants without reporting rotation approval", want)
		}
	}
	checkStale(0)
	store.issued.Grants = append(store.issued.Grants, control.Grant{ConnectionID: control.DatasetConnection, Database: control.DatasetDatabase, Collection: "sales", Generation: "old", Fields: []string{"amount"}})
	checkStale(1)
	store.issued.Grants[0].Generation = "rotated"
	checkStale(2)
	request("PUT", "", `{"enabled":false}`, 200)
	checkStale(2)
	store.issued.Revoked = true
	checkStale(0)
	store.issued.Revoked = false
	past := time.Now().Add(-time.Hour)
	store.issued.ExpiresAt = &past
	checkStale(0)
	for _, role := range []string{control.RoleViewer, control.RoleEditor} {
		account := control.Account{Role: role}
		for method, path := range map[string]string{"GET": "/tokens", "POST": "/tokens", "PUT": "", "DELETE": "/tokens/123"} {
			if consoleAccess(account, httptest.NewRequest(method, "/api/v1/admin/mcp"+path, nil)) {
				t.Fatalf("%s could administer MCP", role)
			}
		}
	}
}
