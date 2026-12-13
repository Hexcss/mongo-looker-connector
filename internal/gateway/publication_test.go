package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

const proposal = `{"id":"daily","connectionId":"demo","database":"sales","collection":"orders","pipeline":[],"fields":[{"name":"amount","type":"NUMBER"},{"name":"region","type":"TEXT"},{"name":"orderedAt","type":"YEAR_MONTH_DAY_SECOND"}]`

const reportCase = `,"reportFields":["amount"],"dateRange":{"field":"orderedAt","startDate":"2026-11-01","endDate":"2026-11-30"},"dimensionFilters":[[{"field":"region","type":"TEXT","values":["North"]}]]`

func publicationServer(t *testing.T, db string, opts *options.ClientOptions) (*Server, *workspaceCatalog) {
	t.Helper()
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Disconnect(context.Background()) })
	s := &Server{mux: http.NewServeMux(), connections: map[string]connection{
		"demo": {generation: "source", client: client, databases: map[string][]string{db: {"orders"}}},
	}}
	s.routes("dev", "test")
	c := new(workspaceCatalog)
	s.EnableAdmin(c, func(context.Context, string) bool { return true }, http.NotFoundHandler())
	return s, c
}

func publicationRequest(t *testing.T, s *Server, endpoint, body string, status int) string {
	t.Helper()
	method := "POST"
	if endpoint == "datasets/daily" {
		method = "PUT"
	}
	r := httptest.NewRequest(method, "/api/v1/admin/"+endpoint, strings.NewReader(body+"}"))
	r.Header.Set("X-MLC-Admin-Assertion", "operator")
	r.Header.Set("X-MLC-Request", "console")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status || w.Header().Get("X-MLC-Cache") != "" || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("%s: status %d, want %d: %s", endpoint, w.Code, status, w.Body.String())
	}
	return w.Body.String()
}

func publicationBatch(rows ...any) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "sales.orders", "firstBatch": rows}}}
}

func TestPublicationReportValidation(t *testing.T) {
	opts := options.Client()
	full := publicationBatch(bson.M{"c0": 42, "c1": "secret"})
	empty := publicationBatch([]any{}...)
	opts.Deployment = drivertest.NewMockDeployment(full, empty, full, empty, empty)
	s, c := publicationServer(t, "sales", opts)
	check := func(body string, count int, fields, missing []string) {
		t.Helper()
		value := publicationRequest(t, s, "datasets/validate", body, 200)
		var got struct {
			Valid, Empty                bool
			RowCount                    int
			ReportFields, MissingFields []string
		}
		if err := json.Unmarshal([]byte(value), &got); err != nil || !got.Valid || got.Empty != (count == 0) || got.RowCount != count ||
			!slices.Equal(got.ReportFields, fields) || got.MissingFields == nil || !slices.Equal(got.MissingFields, missing) || strings.Contains(value, "rows") || c.dataset.ID != "" {
			t.Fatalf("unexpected validation response %s (dataset %q)", value, c.dataset.ID)
		}
	}
	all := []string{"amount", "region", "orderedAt"}
	check(proposal, 1, all, []string{"orderedAt"})
	check(proposal, 0, all, nil)
	check(proposal+reportCase, 0, []string{"amount"}, []string{"orderedAt"})
	publicationRequest(t, s, "datasets", proposal, 201)
	if c.dataset.SourceGeneration != "source" {
		t.Fatal("publication lost source generation")
	}
}

func TestPublicationRequiresCurrentRevisionAndAuthorizedFieldsAndJoins(t *testing.T) {
	opts := options.Client()
	opts.Deployment = drivertest.NewMockDeployment()
	s, c := publicationServer(t, "sales", opts)
	for _, test := range []string{
		`,"reportFields":["private"]`, `,"filters":{"private":true}`,
		strings.Replace(reportCase, "region", "private", 1),
		strings.Replace(reportCase, "orderedAt", "amount", 1),
		strings.Replace(reportCase, "2026-11-30", "2026-10-01", 1),
	} {
		publicationRequest(t, s, "datasets/validate", proposal+test, 400)
	}
	lookup := strings.Replace(proposal, `"pipeline":[]`, `"pipeline":[{"$lookup":{"from":"customers","localField":"customer","foreignField":"_id","as":"customer"}}]`, 1)
	for _, path := range []string{"datasets/validate", "datasets"} {
		publicationRequest(t, s, path, lookup, 404)
	}
	c.dataset = control.Dataset{ID: "daily", Revision: "new"}
	publicationRequest(t, s, "datasets/validate", proposal+`,"revision":"old"`, 409)
	publicationRequest(t, s, "datasets/validate", proposal, 409)
}

func TestPublicationRejectsLateDriftAndOverflow(t *testing.T) {
	for _, tc := range []struct {
		name          string
		count, status int
		fragment      string
	}{
		{"late drift", 101, 400, "amount"},
		{"overflow", 1001, 413, "1,000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := make([]any, tc.count)
			for i := range rows {
				rows[i] = bson.M{"c0": 42}
			}
			if tc.status == 400 {
				rows[len(rows)-1] = bson.M{"c0": "secret"}
			}
			opts := options.Client()
			raw, result := publicationBatch(bson.M{"amount": 42}), publicationBatch(rows...)
			opts.Deployment = drivertest.NewMockDeployment(result, result, raw, result, raw, result, result)
			s, c := publicationServer(t, "sales", opts)
			for _, path := range []string{"datasets/validate", "datasets"} {
				got := publicationRequest(t, s, path, proposal, tc.status)
				if !strings.Contains(got, tc.fragment) || strings.Contains(got, "rowCount") {
					t.Fatalf("expected actionable error with no partial result: %s", got)
				}
			}
			t.Setenv("MLC_LOOKER_CONNECTOR_ID", "example-deployment")
			t.Setenv("MLC_LOOKER_GATEWAY_ORIGIN", "https://gateway.example")
			input := strings.Split(proposal, `,"fields"`)[0]
			publicationRequest(t, s, "workspace/open", input, tc.status)
			token := control.Token{MCP: true, AllowPublish: true, Grants: []control.Grant{{ConnectionID: "demo", Database: "sales", Collection: "orders", Generation: "source"}}}
			r := httptest.NewRequest("POST", "/mcp", strings.NewReader(input+`,"fields":["amount"]}`))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.publishMCPDataset(w, r.WithContext(context.WithValue(r.Context(), tokenContextKey{}, &token)))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.fragment) || c.dataset.ID != "" {
				t.Fatalf("MCP validation failed: %d %s (dataset %q)", w.Code, w.Body.String(), c.dataset.ID)
			}
			c.dataset = control.Dataset{ID: "daily", Revision: "current"}
			publicationRequest(t, s, "datasets/daily", proposal+`,"revision":"current"`, tc.status)
			if c.dataset.Revision != "current" {
				t.Fatal("failed publication changed the active revision")
			}
		})
	}
}

func TestMongoPublicationUsesChartLimitsAndFilterOnlyFields(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable server")
	}
	dbName := "mlc_publish_" + bson.NewObjectID().Hex()
	s, c := publicationServer(t, dbName, options.Client().ApplyURI(uri))
	db := s.connections["demo"].client.Database(dbName)
	defer db.Drop(context.Background())
	coll := db.Collection("orders")
	docs := make([]any, 150)
	for i := range docs {
		docs[i] = bson.M{"_id": i, "amount": 42, "region": []string{"North", "West"}[i%2], "orderedAt": time.Date(2026, 11, i+1, 23, 59, 59, 0, time.UTC)}
	}
	if _, err := coll.InsertMany(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(proposal, "sales", dbName, 1)
	got := publicationRequest(t, s, "datasets/validate", body+reportCase, 200)
	if !strings.Contains(got, `"rowCount":15`) || !strings.Contains(got, `"reportFields":["amount"]`) {
		t.Fatal(got)
	}
	// The incompatible value falls beyond both preview and schema sampling,
	// and outside the report's date range.
	if _, err := coll.InsertOne(t.Context(), bson.M{"_id": 151, "amount": "secret"}); err != nil {
		t.Fatal(err)
	}
	publicationRequest(t, s, "datasets/validate", body+reportCase, 400)
	publicationRequest(t, s, "datasets", body, 400)
	t.Setenv("MLC_LOOKER_CONNECTOR_ID", "example-deployment")
	t.Setenv("MLC_LOOKER_GATEWAY_ORIGIN", "https://gateway.example")
	publicationRequest(t, s, "workspace/open", strings.Split(body, `,"fields"`)[0], 400)
	if c.dataset.ID != "" {
		t.Fatal("saved incompatible data")
	}
	if _, err := coll.DeleteOne(t.Context(), bson.M{"_id": 151}); err != nil {
		t.Fatal(err)
	}
	more := make([]any, 851)
	for i := range more {
		more[i] = bson.M{"_id": 150 + i, "amount": 11}
	}
	if _, err := coll.InsertMany(t.Context(), more); err != nil {
		t.Fatal(err)
	}
	publicationRequest(t, s, "datasets/validate", body+reportCase, 413)
	publicationRequest(t, s, "workspace/open", strings.Split(body, `,"fields"`)[0], 413)
	bounded := strings.Replace(body, `"pipeline":[]`, `"pipeline":[{"$match":{"_id":{"$lt":1000}}}]`, 1)
	if got := publicationRequest(t, s, "datasets/validate", bounded, 200); !strings.Contains(got, `"rowCount":1000`) {
		t.Fatal(got)
	}
}
