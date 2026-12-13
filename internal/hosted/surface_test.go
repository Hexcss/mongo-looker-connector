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
	for _, mode := range []string{"admin", "reporting"} {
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
			r := httptest.NewRequest(tc.method, "http://localhost:8093"+tc.path, strings.NewReader("{}"))
			r.Header.Set("Content-Type", "application/json")
			if !tc.public {
				r.Header.Set("Origin", "http://localhost:8093")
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
	for _, mode := range []string{"", "reports"} {
		t.Setenv("MLC_HOSTED_MODE", mode)
		if _, err := OpenStandalone(backend.URL); err == nil {
			t.Errorf("accepted standalone mode %q", mode)
		}
	}
}

func TestStandaloneAdminRejectsForwardedPublicHost(t *testing.T) {
	t.Setenv("MLC_HOSTED_MODE", "admin")
	handler, err := OpenStandalone("http://gateway:8080")
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"reports.example", "reports.example:8080", "localhost.example"} {
		for _, path := range []string{"/", "/admin/mark.svg", "/session/login", "/api/v1/admin/me"} {
			req := httptest.NewRequest(http.MethodGet, "https://"+host+path, nil)
			req.Header.Set("X-Forwarded-Host", "localhost")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("expected 404 for %s%s, got %d", host, path, rec.Code)
			}
		}
	}
	for _, host := range []string{"localhost:8093", "127.0.0.1:8093", "[::1]:8093"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("private access failed for %s: %d", host, rec.Code)
		}
	}
}

func TestAdminDiagnostics(t *testing.T) {
	if got := routeTemplate("/api/v1/admin/connections/critical/test"); got != "/api/v1/admin/connections/{id}/test" {
		t.Fatal(got)
	}
}
