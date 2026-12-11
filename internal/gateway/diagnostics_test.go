package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestRequestDiagnosticsGiveSafeStageAndReference(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	t.Setenv("GATEWAY_TEST_URI", "mongodb://user:canary-password@127.0.0.1:1/")
	s, err := Open(config, "dev", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	const spoof = "0123456789abcdef0123456789abcdef"
	const body = `{"connectionId":"demo","database":"analytics","collection":"orders","fields":["_id"],"pipeline":[{"$match":{"customer":"canary-customer"}},{"$unsupportedCanary":{}}]}`
	r := httptest.NewRequest("POST", "/api/v1/query", strings.NewReader(body))
	r.Header.Set("X-Request-ID", spoof)
	r.Header.Set("Authorization", "Bearer canary-token")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var response struct {
		Error struct {
			Code, Reason, RequestID, Message string
			Stage                            int
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	id := w.Header().Get("X-Request-ID")
	if w.Code != 400 || !regexp.MustCompile("^[a-f0-9]{32}$").MatchString(id) || id == spoof ||
		response.Error.RequestID != id || response.Error.Stage != 2 || response.Error.Code != "invalid_request" ||
		response.Error.Reason == "" || !strings.Contains(response.Error.Message, "2") {
		t.Fatalf("unexpected diagnostics: %d %v", w.Code, response)
	}
	var entry map[string]any
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil || entry["request_id"] != id ||
		entry["route"] != "POST /api/v1/query" || entry["status"] != float64(400) || entry["duration_ms"] == nil ||
		entry["error_code"] != response.Error.Code || entry["reason"] != response.Error.Reason {
		t.Fatalf("request log and response disagree: %v", entry)
	}
	for _, path := range []string{"/api/v1/connections/canary-account/databases?canary-param", "//canary-path", "/canary-path"} {
		s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	if strings.Contains(strings.ToLower(logs.String()+w.Body.String()), "canary") || strings.Contains(logs.String(), spoof) {
		t.Fatal("request diagnostics exposed client data")
	}
}
