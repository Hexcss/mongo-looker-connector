package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

type grantReviewFixture struct {
	reportingFixture
	managed control.Connection
}

func (f *grantReviewFixture) Connections(context.Context) ([]control.Connection, error) {
	return []control.Connection{f.managed}, nil
}

func (f *grantReviewFixture) GetConnection(_ context.Context, id string) (control.Connection, error) {
	if f.managed.ID != id {
		return control.Connection{}, control.ErrNotFound
	}
	return f.managed, nil
}

func (f *grantReviewFixture) IssueMCPToken(ctx context.Context, label string, grants []control.Grant, end time.Time, _, _ bool) (control.Token, string, error) {
	return f.IssueReportingToken(ctx, label, grants, &end, "")
}

// Exercise both issuance endpoints against the exact catalog returned to the
// owner. A successful response must pin the same definitions used for review.
func TestFirstGrantReview(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=20")
	for _, path := range []string{"tokens", "mcp/tokens"} {
		t.Run(path, func(t *testing.T) {
			f := &grantReviewFixture{}
			s, err := OpenAdmin(config, "dev", "test", f, func(_ context.Context, v string) bool { return v == "test" }, http.NotFoundHandler())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close(t.Context())
			f.managed = control.Connection{ID: "managed", Generation: "private-version", Revision: "r1", Databases: map[string][]string{"analytics": {"orders"}}}
			f.dataset = control.Dataset{ID: "sales", ConnectionID: "managed", Database: "analytics", Collection: "orders", SourceGeneration: f.managed.Generation, Revision: "v1", Pipeline: []byte("[]"), Fields: []engine.Field{{Name: "amount", Type: "NUMBER"}}}
			request := func(method, resource, body string, status int) string {
				t.Helper()
				r := httptest.NewRequest(method, "/api/v1/admin/"+resource, strings.NewReader(body))
				r.Header.Set("X-MLC-Admin-Assertion", "test")
				r.Header.Set("X-MLC-Request", "console")
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				result := w.Body.String()
				if w.Code != status || status == 409 && (!strings.Contains(result, "approval_required") || strings.Contains(result, "secret") || f.issued.ID != "") {
					t.Fatalf("%s %s: expected %d without issuing any rejected grant, got %d", method, resource, status, w.Code)
				}
				if strings.Contains(result, s.connections["demo"].generation) || strings.Contains(result, "private-version") {
					t.Fatal("private generation exposed")
				}
				return result
			}
			raw := `{"connectionId":"demo","database":"analytics","collection":"orders"}`
			managed := strings.Replace(raw, "demo", "managed", 1)
			dataset := `{"datasetId":"sales","fields":["amount"]}`
			issue := func(status int, grants ...string) {
				t.Helper()
				request("POST", path, `{"label":"Reports","expiresAt":"2099-12-01T22:00:00Z","grants":[`+strings.Join(grants, ",")+`]}`, status)
			}
			issue(409, raw)
			issue(409, dataset)

			reviews := map[string]string{}
			for _, resource := range []string{"connections", "datasets"} {
				var result map[string][]struct{ ID, GrantRevision string }
				if err := json.Unmarshal([]byte(request("GET", resource, "", 200)), &result); err != nil {
					t.Fatal(err)
				}
				for _, item := range result[resource] {
					if item.GrantRevision == "" {
						t.Fatal("missing review fingerprint", item.ID)
					}
					reviews[item.ID] = item.GrantRevision
				}
			}
			approve := func(grant, id string) string {
				return strings.TrimSuffix(grant, "}") + `,"grantRevision":"` + reviews[id] + `"}`
			}
			issue(409, approve(raw, "managed"))
			issue(409, approve(dataset, "managed"))
			issue(409, approve(raw, "demo"), dataset)
			raw, managed, dataset = approve(raw, "demo"), approve(managed, "managed"), approve(dataset, "sales")
			issue(201, raw, managed, dataset)
			pinned := f.issued
			if len(pinned.Grants) != 3 || pinned.Grants[0].Generation != s.connections["demo"].generation || pinned.Grants[1].Generation != f.managed.Generation || pinned.Grants[2].Generation != "v1" {
				t.Fatal("key was not pinned to reviewed generations")
			}
			f.issued = control.Token{}
			static := s.connections["demo"]
			changed := static
			changed.generation = "replaced"
			s.connections["demo"] = changed
			issue(409, raw)
			changed = static
			changed.databases = map[string][]string{"analytics": {"orders", "new"}}
			s.connections["demo"] = changed
			issue(409, raw)
			s.connections["demo"] = static

			f.managed.Revision = "r2"
			issue(409, managed)
			issue(409, dataset)
			f.managed.Revision = "r1"
			f.managed.Databases["analytics"] = []string{"returns"}
			issue(409, managed)
			issue(409, dataset)
			if strings.Contains(request("GET", "datasets", "", 200), "grantRevision") {
				t.Fatal("inaccessible source offered for approval")
			}
			f.managed.Databases["analytics"] = []string{"orders"}
			f.managed.ID = "deleted"
			issue(409, managed)
			f.managed.ID = "managed"
			f.managed.Generation = "recreated"
			issue(409, managed)
			issue(409, dataset)
			f.managed.Generation = f.dataset.SourceGeneration
			f.dataset.ID = "deleted"
			issue(409, dataset)
			f.dataset.ID = "sales"
			f.dataset.Revision = "v2"
			issue(409, raw, dataset)
			sources, datasets, err := s.grantInventory(t.Context())
			if err != nil || grantCurrent(pinned.Grants[2], sources, datasets) || !grantCurrent(pinned.Grants[1], sources, datasets) {
				t.Fatal("a prior token followed a republication or lost an unaffected grant")
			}
		})
	}
}
