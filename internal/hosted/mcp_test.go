package hosted

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostedMCP(t *testing.T) {
	key := "mlcmcp_" + strings.Repeat("0", 32) + "." + strings.Repeat("a", 43)
	marked := true
	calls := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.RequestURI() != "/mcp" || r.Header.Get("X-MLC-MCP-Token") != key ||
			r.Header.Get("Accept") != "application/json, text/event-stream" || r.Header.Get("MCP-Protocol-Version") != "2025-11-25" {
			t.Fatal("wrong MCP upstream request")
		}
		for _, k := range []string{"Authorization", "Cookie", "X-MLC-Admin-Assertion", "X-MLC-Token", "X-MLC-Hosted-Session", "Origin"} {
			if r.Header.Get(k) != "" {
				t.Fatalf("unexpected upstream header %s", k)
			}
		}
		if marked {
			w.Header().Set("X-MLC-MCP-Authorized", "true")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer backend.Close()
	p := proxy{gateway: backend.URL, client: backend.Client()}
	send := func(path, token, origin string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-MLC-MCP-Token", "forged")
		r.Header.Set("X-MLC-Admin-Assertion", "untrusted")
		r.Header.Set("Cookie", "something=private")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
	}
	send("/mcp", key, "", 200)
	send("/mcp", key, "https://example.com", 200)
	send("/mcp", key, "https://other.invalid", 403)
	send("/mcp?", key, "", 400)
	send("/mcp", strings.Replace(key, "mlcmcp_", "mlc_", 1), "", 401)
	send("/mcp", "", "", 401)
	marked = false
	send("/mcp", key, "", 502)
	if calls != 3 {
		t.Fatalf("%d upstream calls", calls)
	}
	if routeTemplate("/api/v1/admin/mcp/tokens/"+strings.Repeat("a", 32)) != "/api/v1/admin/mcp/tokens/{id}" {
		t.Fatal("MCP token ID must not appear in route logs")
	}
}

func TestAuthenticatedMCPRequestsReleaseAdmission(t *testing.T) {
	checked := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		checked++
		if checked <= 12 {
			w.Header().Set("X-MLC-MCP-Authorized", "true")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(401)
	}))
	defer up.Close()
	p := proxy{gateway: up.URL, client: up.Client()}
	for i := 1; i <= 13; i++ {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer mlcmcp_"+strings.Repeat("0", 32)+"."+strings.Repeat("A", 43))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if checked != i || i <= 12 && w.Code != 200 || i == 13 && w.Code != 401 {
			t.Fatalf("request %d: upstream checks %d, HTTP %d", i, checked, w.Code)
		}
	}
}
