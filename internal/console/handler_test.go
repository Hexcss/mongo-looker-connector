package console

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleServesEmbeddedAssets(t *testing.T) {
	handler := Handler()
	for _, path := range []string{"/", "/console.css", "/console.js", "/mark.svg", "/inter.woff2"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK || res.Body.Len() == 0 {
			t.Errorf("%s: empty or unavailable asset (%d)", path, res.Code)
		}
		policy := res.Header().Get("Content-Security-Policy")
		if path == "/" && (!strings.Contains(policy, "script-src 'self'") || !strings.Contains(policy, "font-src 'self';") || res.Header().Get("Cache-Control") != "no-store") {
			t.Error("console document missing browser protections")
		}
	}
}
