package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

var testMCPKey = "mlcmcp_" + strings.Repeat("0", 32) + "." + strings.Repeat("A", 43)

type mcpQueryFixture struct {
	datasetTestCatalog
	credential control.Token
	err        error
	saved      control.QueryDraft
}

func (f *mcpQueryFixture) AuthenticateMCP(_ context.Context, raw string) (control.Token, error) {
	if raw != testMCPKey {
		return control.Token{}, control.ErrUnauthorized
	}
	return f.credential, f.err
}

func (f *mcpQueryFixture) SaveQueryDraft(_ context.Context, d control.QueryDraft) error {
	f.saved = d
	return nil
}

func mcpTestGateway(t *testing.T, replies ...bson.D) (*Server, *mcpQueryFixture) {
	t.Helper()
	opts := options.Client()
	opts.Deployment = drivertest.NewMockDeployment(replies...)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Disconnect(context.Background()) })
	s := &Server{mux: http.NewServeMux(), connections: map[string]connection{
		"demo": {generation: "v1", client: client, databases: map[string][]string{"sales": {"orders", "regions"}}},
	}}
	s.routes("test", "test")
	f := &mcpQueryFixture{credential: control.Token{ID: "agent", MCP: true, Grants: []control.Grant{{ConnectionID: "demo", Database: "sales", Collection: "orders", Generation: "v1"}}}}
	s.EnableAdmin(f, func(context.Context, string) bool { return true }, http.NotFoundHandler())
	return s, f
}

func mcpPost(s *Server, body string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header = headers.Clone()
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("MCP-Protocol-Version", "2025-11-25")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestMCPRequiresCurrentDedicatedCredential(t *testing.T) {
	s, f := mcpTestGateway(t)
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	key := "Bearer " + testMCPKey
	for _, tc := range []struct {
		name   string
		header http.Header
		code   int
	}{
		{"missing", http.Header{}, 401},
		{"incomplete key", http.Header{"Authorization": {"Bearer mlcmcp_fixture"}}, 401},
		{"reporting bearer", http.Header{"Authorization": {"Bearer mlc_valid"}}, 401},
		{"wrong authentication scheme", http.Header{"Authorization": {testMCPKey}}, 401},
		{"admin assertion", http.Header{"X-Mlc-Admin-Assertion": {"proof"}}, 401},
		{"mixed admin credential", http.Header{"Authorization": {key}, "X-Mlc-Admin-Assertion": {"proof"}}, 401},
		{"mixed report credential", http.Header{"Authorization": {key}, "X-Mlc-Token": {"mlc_valid"}}, 401},
		{"ambiguous MCP key", http.Header{"Authorization": {key}, "X-Mlc-Mcp-Token": {testMCPKey}}, 401},
		{"duplicate header", http.Header{"Authorization": {key, key}}, 401},
		{"cross origin", http.Header{"Authorization": {key}, "Origin": {"https://other.example"}}, 403},
		{"direct", http.Header{"Authorization": {key}}, 200},
		{"proxied", http.Header{"X-Mlc-Mcp-Token": {testMCPKey}, "Authorization": {"Bearer eyJtest.transport.signature"}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := mcpPost(s, body, tc.header)
			if w.Code != tc.code || (w.Header().Get("X-MLC-MCP-Authorized") == "true") != (tc.code == 200) {
				t.Fatalf("status %d marker %q body %s", w.Code, w.Header().Get("X-MLC-MCP-Authorized"), w.Body.String())
			}
		})
	}
	auth := http.Header{"Authorization": {key}}
	for _, tc := range []struct {
		err  error
		code int
	}{{control.ErrUnauthorized, 401}, {control.ErrMCPDisabled, 404}, {errors.New("store unavailable"), 503}} {
		f.err = tc.err
		w := mcpPost(s, body, auth)
		if w.Code != tc.code || w.Header().Get("X-MLC-MCP-Authorized") != "" || strings.Contains(w.Body.String(), "store unavailable") {
			t.Fatalf("credential recheck: %d %s", w.Code, w.Body.String())
		}
	}
	f.err = nil
	for _, tc := range []struct {
		body string
		want int
	}{{"[" + body + "]", 400}, {strings.Repeat(" ", requestLimit+1), 413}} {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(tc.body))
		r.Header.Set("Authorization", key)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("request bounds: got %d, want %d", w.Code, tc.want)
		}
	}
	for _, path := range []string{"/api/v1/connections", "/api/v1/admin/connections"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", key)
		r.Header.Set("X-MLC-Admin-Assertion", "proof")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("MCP key accepted elsewhere: %s %d", path, w.Code)
		}
	}
	s.admin = nil
	if w := mcpPost(s, body, auth); w.Code != 404 {
		t.Fatalf("static deployment status %d", w.Code)
	}
}

type mcpTestTransport struct{ server *Server }

func (t mcpTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+testMCPKey)
	w := httptest.NewRecorder()
	t.server.ServeHTTP(w, r)
	res := w.Result()
	res.Request = r
	return res, nil
}

func TestMCPClientQueriesRespectLiveGrants(t *testing.T) {
	reply := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "sales.orders", "firstBatch": bson.A{bson.M{"region": "west"}}}}}
	s, f := mcpTestGateway(t, reply)
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://gateway.test/mcp", HTTPClient: &http.Client{Transport: mcpTestTransport{s}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"explain_query", "get_schema", "list_collections", "list_connections", "list_databases", "run_query"}) {
		t.Fatalf("tools %v", names)
	}
	call := func(tool, args string, wantError bool) string {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil || len(res.Content) != 1 || res.IsError != wantError {
			t.Fatalf("%s result %#v error %v", tool, res, err)
		}
		data, ok := res.Content[0].(*mcp.TextContent)
		if !ok || !json.Valid([]byte(data.Text)) || (!wantError && res.StructuredContent == nil) {
			t.Fatalf("%s invalid tool content %#v", tool, res)
		}
		return data.Text
	}
	if data := call("list_connections", "{}", false); data != `{"connections":["demo"]}` {
		t.Fatal(data)
	}
	const base = `{"connectionId":"demo","database":"sales","collection":"orders"`
	const join = `[{"$lookup":{"from":"regions","localField":"region","foreignField":"_id","as":"r"}}]`
	for _, tool := range []string{"get_schema", "explain_query", "run_query"} {
		args := base + `,"pipeline":` + join
		if tool == "run_query" {
			args += `,"fields":["region"]`
		}
		msg := call(tool, args+"}", true)
		if !strings.Contains(msg, `"code":"not_found"`) || !strings.Contains(msg, `"requestId":`) {
			t.Fatalf("foreign grant: %s", msg)
		}
	}
	if msg := call("explain_query", base+`,"pipeline":[{"$out":"regions"}]}`, true); !strings.Contains(msg, `"code":`) {
		t.Fatal(msg)
	}
	if data := call("run_query", base+`,"fields":["region"],"pipeline":[{"$limit":1}]}`, false); data != `{"fields":["region"],"rows":[["west"]]}` {
		t.Fatal(data)
	}
	f.dataset = control.Dataset{ID: "revenue", Revision: "r1", SourceGeneration: "v1", ConnectionID: "demo", Database: "sales", Collection: "orders", Pipeline: json.RawMessage("[]"), Fields: []engine.Field{{Name: "region", Type: "TEXT"}, {Name: "amount", Type: "NUMBER"}}}
	f.credential.Grants = []control.Grant{{ConnectionID: control.DatasetConnection, Database: control.DatasetDatabase, Collection: "revenue", Generation: "r1", Fields: []string{"region"}}}
	const ds = `{"connectionId":"@datasets","database":"published","collection":"revenue"`
	if data := call("get_schema", ds+"}", false); data != `{"fields":[{"name":"region","type":"TEXT"}],"stableChartOrder":true}` {
		t.Fatal(data)
	}
	call("run_query", ds+`,"fields":["amount"]}`, true)
	call("get_schema", base+"}", true)
	f.err = control.ErrUnauthorized
	if _, err := session.ListTools(ctx, nil); err == nil {
		t.Fatal("session accepted revoked credential")
	}
}

func TestMCPDraftKeepsCompoundSortOrder(t *testing.T) {
	s, f := mcpTestGateway(t)
	f.credential.AllowDrafts = true
	const pipeline = `[{"$sort":{"z":-1,"a":1}},{"$limit":5}]`
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"save_query_draft","arguments":{"connectionId":"demo","database":"sales","collection":"orders","name":"Rank orders","pipeline":` + pipeline + `}}}`
	w := mcpPost(s, body, http.Header{"Authorization": {"Bearer " + testMCPKey}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"reviewUrl":`) || f.saved.PipelineText != pipeline {
		t.Fatalf("saved %q status %d response %s", f.saved.PipelineText, w.Code, w.Body.String())
	}
	f.credential.AllowDrafts = false
	f.saved = control.QueryDraft{}
	w = mcpPost(s, body, http.Header{"Authorization": {"Bearer " + testMCPKey}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"error":`) || f.saved.ID != "" {
		t.Fatalf("read-only credential saved draft: %s", w.Body.String())
	}
	if w.Header().Get(diagnostic.RequestID) == "" {
		t.Fatal("missing diagnostic request ID")
	}
}

func TestMCPPublishRequiresIndependentPermissionAndNamespace(t *testing.T) {
	s, f := mcpTestGateway(t)
	headers := http.Header{"Authorization": {"Bearer " + testMCPKey}}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"publish_dataset","arguments":{"id":"order_regions","connectionId":"demo","database":"sales","collection":"regions","pipeline":[],"fields":["region"]}}}`
	for _, permissions := range []mcpPermissions{mcpRead, mcpDraft, mcpPublish, mcpDraft | mcpPublish} {
		f.credential.AllowDrafts = permissions&mcpDraft != 0
		f.credential.AllowPublish = permissions&mcpPublish != 0
		w := mcpPost(s, list, headers)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"name":"publish_dataset"`) != f.credential.AllowPublish || strings.Contains(w.Body.String(), `"name":"save_query_draft"`) != f.credential.AllowDrafts {
			t.Fatalf("wrong tools for %d: %s", permissions, w.Body.String())
		}
		w = mcpPost(s, call, headers)
		if w.Code != 200 || (f.credential.AllowPublish && !(strings.Contains(w.Body.String(), `"isError":true`) && strings.Contains(w.Body.String(), "not_found"))) || (!f.credential.AllowPublish && !strings.Contains(w.Body.String(), `"error":`)) {
			t.Fatalf("publish should be hidden or its namespace refused: %s", w.Body.String())
		}
	}
}

func TestMCPCanonicalBrowserOriginAtTLSProxy(t *testing.T) {
	t.Setenv("MLC_MCP_ORIGIN", "https://gateway.example.org")
	s, _ := mcpTestGateway(t)
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	for _, tc := range []struct {
		origin string
		status int
	}{
		{"https://gateway.example.org", 200}, {"https://other.example.org", 403},
		{"http://example.com", 403}, {"", 200},
	} {
		h := http.Header{"Authorization": {"Bearer " + testMCPKey}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"other.example.org"}}
		if tc.origin != "" {
			h.Set("Origin", tc.origin)
		}
		if got := mcpPost(s, body, h).Code; got != tc.status {
			t.Fatalf("origin %q: HTTP %d, want %d", tc.origin, got, tc.status)
		}
	}
}

type holdingMCPAuth struct {
	catalog
	entered chan struct{}
	release chan struct{}
}

func (f *holdingMCPAuth) AuthenticateMCP(ctx context.Context, raw string) (control.Token, error) {
	f.entered <- struct{}{}
	select {
	case <-f.release:
		return f.catalog.AuthenticateMCP(ctx, raw)
	case <-ctx.Done():
		return control.Token{}, ctx.Err()
	}
}

func TestMCPBoundsConcurrentCatalogChecks(t *testing.T) {
	s, f := mcpTestGateway(t)
	hold := &holdingMCPAuth{catalog: f, entered: make(chan struct{}, 5), release: make(chan struct{})}
	s.admin.store = hold
	var finished sync.WaitGroup
	defer func() { close(hold.release); finished.Wait() }()
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	header := http.Header{"Authorization": {"Bearer " + testMCPKey}}
	for range 4 {
		finished.Go(func() { mcpPost(s, body, header) })
		<-hold.entered
	}
	if w := mcpPost(s, body, header); w.Code != 429 || w.Header().Get("Retry-After") == "" || len(hold.entered) != 0 {
		t.Fatalf("busy catalog returned HTTP %d", w.Code)
	}
}
