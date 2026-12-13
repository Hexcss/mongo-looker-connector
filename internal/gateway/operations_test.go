package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
)

type operationsStore struct {
	testCatalog
	ready func(context.Context) error
}

func (s *operationsStore) Ready(ctx context.Context) error { return s.ready(ctx) }

func probeGateway(t *testing.T, server *Server, cred, path, body string, status int) string {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-MLC-Request", "console")
	switch cred {
	case "owner":
		r.Header.Set("X-MLC-Admin-Assertion", "proof")
	case "report":
		r.Header.Set("X-MLC-Token", "mlc_valid")
	case "agent":
		r.Header.Set("X-MLC-MCP-Token", "mlcmcp_invalid")
	}
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	payload := w.Body.String()
	if w.Code != status || strings.Contains(payload, "secret") || strings.Contains(payload, "127.0.0.1") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Request-ID") == "" {
		t.Fatalf("%s %s: wanted status %d, received %d %q", method, path, status, w.Code, payload)
	}
	return payload
}

func operationsGateway(t *testing.T, store *operationsStore, config string) *Server {
	t.Helper()
	server, err := OpenAdmin(config, "test", "test", store, func(_ context.Context, s string) bool { return s == "proof" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close(context.Background()) })
	return server
}

func TestReadinessDistinguishesLivenessCatalogAndSources(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://reader:secret@127.0.0.1:1/?serverSelectionTimeoutMS=40")
	store := &operationsStore{ready: func(context.Context) error { return errors.New("secret") }}
	server := operationsGateway(t, store, config)
	probeGateway(t, server, "", "/health", "", 200)
	for _, path := range []string{"/ready", "/api/v1/admin/readiness"} {
		cred := ""
		if path != "/ready" {
			cred = "owner"
		}
		if response := probeGateway(t, server, cred, path, "", 503); !strings.Contains(response, "catalog_unavailable") {
			t.Error(response)
		}
	}
	store.ready = func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 2*time.Second {
			return errors.New("unbounded readiness call")
		}
		return nil
	}
	for _, path := range []string{"/ready", "/api/v1/admin/readiness"} {
		var result struct{ Status string }
		response := probeGateway(t, server, "owner", path, "", 200)
		if json.Unmarshal([]byte(response), &result) != nil || result.Status != "ready" {
			t.Fatalf("invalid readiness response %s", response)
		}
	}
	if response := probeGateway(t, server, "owner", "/api/v1/admin/connections/demo/test", "{}", 503); !strings.Contains(response, "source_unavailable") {
		t.Error(response)
	}
	probeGateway(t, server, "", "/ready", "", 200)
	probeGateway(t, server, "", "/health", "", 200)
}

func TestOperationsRequireOwnerAndCannotOverrideConnection(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=40")
	server := operationsGateway(t, &operationsStore{}, config)
	const source = "/api/v1/admin/connections/demo/test"
	for path, body := range map[string]string{"/api/v1/admin/readiness": "", source: "{}"} {
		op := "POST"
		if body == "" {
			op = "GET"
		}
		for _, role := range []string{control.RoleViewer, control.RoleEditor} {
			if consoleAccess(control.Account{Role: role}, httptest.NewRequest(op, path, nil)) {
				t.Fatalf("%s may access %s", role, path)
			}
		}
		probeGateway(t, server, "", path, body, 401)
		probeGateway(t, server, "report", path, body, 403)
		probeGateway(t, server, "agent", path, body, 401)
	}
	probeGateway(t, server, "owner", "/api/v1/admin/connections/missing/test", "{}", 404)
	for _, body := range []string{`{"uri":"mongodb://secret"}`, `{"database":"other"}`, `null`} {
		probeGateway(t, server, "owner", source, body, 400)
	}
}

func TestSourceTestChecksEachConfiguredDatabase(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable database")
	}
	t.Setenv("SOURCE", uri)
	t.Setenv("OFFLINE", "mongodb://reader:secret@127.0.0.1:1/?serverSelectionTimeoutMS=40")
	server := operationsGateway(t, &operationsStore{}, `[
 {"id":"online","uriEnv":"SOURCE","databases":{"analytics":["orders"],"crm":["customers"]}},
 {"id":"partial","uriEnv":"SOURCE","databaseURIEnvs":{"crm":"OFFLINE"},"databases":{"analytics":["orders"],"crm":["customers"]}}
 ]`)
	probeGateway(t, server, "owner", "/api/v1/admin/connections/partial/test", "{}", 503)
	response := probeGateway(t, server, "owner", "/api/v1/admin/connections/online/test", "{}", 200)
	var result struct {
		Status    string
		Databases int
	}
	if json.Unmarshal([]byte(response), &result) != nil || result.Status != "ready" || result.Databases != 2 {
		t.Fatalf("unexpected probe result %s", response)
	}
}

func TestStaticReadinessDoesNotNeedSources(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=40")
	s, err := Open(config, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(t.Context())
	probeGateway(t, s, "", "/ready", "", 200)
}
