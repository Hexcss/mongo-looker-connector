package hosted

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostedSurfaceIsolation(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/hosted/login" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	}))
	defer backend.Close()
	for _, mode := range []string{"admin", "reporting", ""} {
		t.Setenv("MLC_HOSTED_MODE", mode)
		proxy, err := OpenStandalone(backend.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			method, path string
			public       bool
			want         int
		}{
			{"GET", "/", false, 200}, {"GET", "/admin/console.js", false, 200}, {"GET", "/api/v1/admin/audit", false, 204},
			{"GET", "/api/v1/admin/readiness", false, 204}, {"POST", "/api/v1/admin/connections/demo/test", false, 204},
			{"POST", "/session/login", false, 401}, {"GET", "/api/v1/connections", true, 401}, {"POST", "/mcp", true, 401},
		} {
			r := httptest.NewRequest(tc.method, "https://host.example"+tc.path, strings.NewReader("{}"))
			r.Header.Set("Content-Type", "application/json")
			if !tc.public {
				r.Header.Set("Origin", "https://host.example")
				r.Header.Set("X-MLC-Request", "console")
				r.AddCookie(&http.Cookie{Name: cookieName, Value: strings.Repeat("x", 43)})
			}
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, r)
			want := tc.want
			if mode == "admin" && tc.public || mode == "reporting" && !tc.public {
				want = 404
			}
			if rec.Code != want {
				t.Errorf("%q %s: got %d want %d", mode, tc.path, rec.Code, want)
			}
		}
	}
	t.Setenv("MLC_HOSTED_MODE", "reports")
	if _, err := OpenStandalone(backend.URL); err == nil {
		t.Error("accepted unknown gateway mode")
	}
}

func TestAdminDiagnostics(t *testing.T) {
	if got := routeTemplate("/api/v1/admin/connections/critical/test"); got != "/api/v1/admin/connections/{id}/test" {
		t.Fatal(got)
	}
}
