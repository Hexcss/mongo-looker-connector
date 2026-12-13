package hosted

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hexcss/mongo-looker-connector/internal/gateway"
)

func TestProxyAndGatewayShareGeneratedRequestID(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	t.Setenv("MLC_TEST_URI", "mongodb://127.0.0.1:1/")
	gw, err := gateway.Open(`[{"id":"demo","uriEnv":"MLC_TEST_URI","databases":{"sales":["orders"]}}]`, "dev", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { gw.Close(context.Background()) })
	backend := httptest.NewServer(gw)
	defer backend.Close()
	p := proxy{gateway: backend.URL, client: backend.Client()}
	const spoof = "0123456789abcdef0123456789abcdef"
	const body = `{"connectionId":"demo","database":"sales","collection":"orders","fields":["_id"],"pipeline":[{"$match":{"customer":"canary-secret"}},{"$unsupportedCanary":0}]}`
	for _, path := range []string{"/api/v1/query", "/api/v1/admin/connections/canary-account"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("X-MLC-Token", "mlc_"+strings.Repeat("0", 32)+"."+strings.Repeat("a", 43))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://"+r.Host)
		r.Header.Set("X-MLC-Request", "console")
		r.Header.Set("X-Request-ID", spoof)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: strings.Repeat("a", 43)})
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		id := w.Header().Get("X-Request-ID")
		if w.Code < 400 || len(id) != 32 || id == spoof {
			t.Fatalf("unexpected status or reference: %d %q", w.Code, id)
		}
		if path == "/api/v1/query" {
			var body struct {
				Error struct {
					RequestID string
					Stage     int
				}
			}
			if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error.RequestID != id || body.Error.Stage != 2 {
				t.Fatal("proxy lost the gateway error reference")
			}
		}
		if strings.Count(logs.String(), id) != 2 || strings.Contains(logs.String(), spoof) || strings.Contains(strings.ToLower(logs.String()), "canary") {
			t.Fatal("logs failed to correlate both services or exposed arbitrary request data")
		}
	}
}

func TestContinuityIngress(t *testing.T) {
	const base = "/api/v1/admin/"
	for input, want := range map[string]string{
		"tokens/" + strings.Repeat("a", 32) + "/rotate": base + "tokens/{id}/rotate",
		"tokens/bad/rotate":                             "unmatched",
		"impact":                                        base + "impact",
		"datasets/validate":                             base + "datasets/validate",
	} {
		if got := routeTemplate(base + input); got != want {
			t.Errorf("%s: %s, want %s", input, got, want)
		}
	}
}
