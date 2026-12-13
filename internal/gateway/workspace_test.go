package gateway

import (
	"context"
	"encoding/json"
	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

type workspaceCatalog struct {
	datasetTestCatalog
	saveDeadline time.Time
}

func (c *workspaceCatalog) SaveDataset(ctx context.Context, d control.Dataset) (control.Dataset, error) {
	c.saveDeadline, _ = ctx.Deadline()
	if d.ID == c.dataset.ID {
		return d, control.ErrConflict
	}
	c.dataset = d
	return d, nil
}
func TestPublishWorkspaceSelection(t *testing.T) {
	t.Setenv("MLC_LOOKER_CONNECTOR_ID", "example-deployment")
	t.Setenv("MLC_LOOKER_GATEWAY_ORIGIN", "https://gateway.example")
	batch := func(doc bson.M) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "sales.orders", "firstBatch": bson.A{doc}}}}
	}
	raw, projected := batch(bson.M{"amount": 42}), batch(bson.M{"c0": 42})
	opts := options.Client()
	opts.Deployment = drivertest.NewMockDeployment(raw, raw, projected, raw, projected, raw, projected)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	s := Server{mux: http.NewServeMux(), connections: map[string]connection{"demo": {client: client, timeout: time.Second, generation: "source", databases: map[string][]string{"sales": {"orders"}}}}}
	s.routes("dev", "test")
	c := new(workspaceCatalog)
	s.EnableAdmin(c, func(context.Context, string) bool { return true }, http.NotFoundHandler())
	call := func(method, path, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/admin/workspace/"+path, strings.NewReader(body))
		r.Header.Set("X-MLC-Admin-Assertion", "operator")
		r.Header.Set("X-MLC-Request", "console")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	const data = `"connectionId":"demo","database":"sales","collection":"orders","pipeline":[{"$limit":1}]`
	preview := call("POST", "preview", "{"+data+"}", 200)
	if preview != `{"fields":[{"name":"amount","type":"NUMBER"}],"rows":[[42]],"filterableFields":["amount"]}` {
		t.Fatal(preview)
	}
	body := `{"id":"orders-daily",` + data + "}"
	result := call("POST", "open", body, 201)
	if time.Until(c.saveDeadline) < 2*time.Second {
		t.Fatal("catalog write inherited short source deadline")
	}
	if c.dataset.SourceGeneration != "source" || string(c.dataset.Pipeline) != `[{"$limit":1}]` {
		t.Fatal("lost pipeline or source generation")
	}
	if call("GET", "looker/orders-daily", "", 200) != result {
		t.Fatal("link changed")
	}
	var handoff map[string]string
	if err := json.Unmarshal([]byte(result), &handoff); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(handoff["url"])
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]string
	if err := json.Unmarshal([]byte(u.Query().Get("connectorConfig")), &cfg); err != nil {
		t.Fatal(err)
	}
	if u.Host != "lookerstudio.google.com" || u.Query().Get("connectorId") != "example-deployment" || !reflect.DeepEqual(cfg, map[string]string{"collection": "orders-daily", "connectionId": "%40datasets", "gatewayOrigin": "https%3A%2F%2Fgateway.example"}) {
		t.Fatal(handoff)
	}
	if call("POST", "open", body, 200) != result {
		t.Fatal("retry changed saved link")
	}
	call("POST", "open", strings.Replace(body, `"$limit":1`, `"$limit":2`, 1), 409)
	call("POST", "preview", strings.Replace("{"+data+"}", "orders", "private", 1), 404)
}

func TestMCPPublishChecksSourceAndOutput(t *testing.T) {
	batch := func(doc bson.M) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "sales.orders", "firstBatch": bson.A{doc}}}}
	}
	raw, projected := batch(bson.M{"amount": 42, "unselected.literal": "outside the published schema"}), batch(bson.M{"c0": 42})
	opts := options.Client()
	opts.Deployment = drivertest.NewMockDeployment(raw, raw, raw, projected, raw, projected)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	s := Server{mux: http.NewServeMux(), connections: map[string]connection{"demo": {generation: "source", client: client, databases: map[string][]string{"sales": {"orders", "customers"}}}}}
	c := new(workspaceCatalog)
	s.EnableAdmin(c, nil, http.NotFoundHandler())
	token := control.Token{MCP: true, AllowPublish: true, Grants: []control.Grant{{ConnectionID: "demo", Database: "sales", Collection: "orders", Generation: "source"}}}
	call := func(tok control.Token, fields, pipeline string, status int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"id":"sales-mcp","connectionId":"demo","database":"sales","collection":"orders","pipeline":`+pipeline+`,"fields":`+fields+"}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.publishMCPDataset(w, r.WithContext(context.WithValue(r.Context(), tokenContextKey{}, &tok)))
		if w.Code != status {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
	}
	readonly := token
	readonly.AllowPublish = false
	readonly.AllowDrafts = true
	call(readonly, `["amount"]`, "[]", 403)
	call(token, `["amount"]`, `[{"$lookup":{"from":"customers","localField":"customer","foreignField":"_id","as":"customer"}}]`, 404)
	call(token, `["missing"]`, "[]", 400)
	call(token, `["amount","amount"]`, "[]", 400)
	call(token, `["amount"]`, "[]", 201)
	call(token, `["amount"]`, "[]", 200)
	if len(c.dataset.Fields) != 1 || c.dataset.Fields[0].Name != "amount" || c.dataset.Fields[0].Type != "NUMBER" {
		t.Fatal(c.dataset.Fields)
	}
}
