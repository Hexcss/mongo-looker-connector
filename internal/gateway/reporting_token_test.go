package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

func TestGrantCurrent(t *testing.T) {
	sources := map[string]control.Connection{"shop": {ID: "shop", Generation: "origin", Databases: map[string][]string{"sales": {"orders"}, "refs": {"regions"}}}}
	ds := control.Dataset{ID: "revenue", ConnectionID: "shop", SourceGeneration: "origin", Database: "sales", Collection: "orders", Revision: "v1", Pipeline: []byte(`[{"$lookup":{"from":{"db":"refs","coll":"regions"},"localField":"region","foreignField":"_id","as":"region"}}]`), Fields: []engine.Field{{Name: "amount", Type: "NUMBER"}}}
	datasets := map[string]control.Dataset{ds.ID: ds}
	raw := control.Grant{ConnectionID: "shop", Database: "sales", Collection: "orders", Generation: "origin"}
	report := control.Grant{ConnectionID: control.DatasetConnection, Database: control.DatasetDatabase, Collection: ds.ID, Generation: "v1", Fields: []string{"amount"}}
	if !grantCurrent(raw, sources, datasets) || !grantCurrent(report, sources, datasets) {
		t.Fatal("live grant marked stale")
	}
	delete(sources["shop"].Databases, "refs")
	if grantCurrent(report, sources, datasets) || !grantCurrent(raw, sources, datasets) {
		t.Fatal("joined source removal should invalidate only the dependent grant")
	}
	sources["shop"].Databases["refs"] = []string{"regions"}
	ds.Revision = "v2"
	datasets[ds.ID] = ds
	if grantCurrent(report, sources, datasets) {
		t.Fatal("stale revision accepted")
	}
	report.Generation = ds.Revision
	report.Fields = []string{"removed"}
	if grantCurrent(report, sources, datasets) {
		t.Fatal("stale field accepted")
	}
	raw.Generation = "old"
	if grantCurrent(raw, sources, datasets) {
		t.Fatal("stale connection accepted")
	}
}

type reportingFixture struct {
	datasetTestCatalog
	original, issued control.Token
	newRevision      string
}

func (f *reportingFixture) GetDataset(ctx context.Context, id string) (control.Dataset, error) {
	if f.newRevision != "" {
		f.dataset.Revision = f.newRevision
	}
	return f.datasetTestCatalog.GetDataset(ctx, id)
}
func (f *reportingFixture) Tokens(context.Context) ([]control.Token, error) {
	return []control.Token{f.original}, nil
}
func (f *reportingFixture) GetReportingToken(_ context.Context, id string) (control.Token, error) {
	if id != f.original.ID {
		return control.Token{}, control.ErrNotFound
	}
	return f.original, nil
}
func (f *reportingFixture) SetReportingTokenExpiry(_ context.Context, id string, end time.Time) error {
	if id != f.original.ID {
		return control.ErrNotFound
	}
	if !end.After(time.Now()) {
		return control.ErrInvalid
	}
	f.original.ExpiresAt = &end
	return nil
}
func (f *reportingFixture) IssueReportingToken(_ context.Context, label string, grants []control.Grant, end *time.Time, replaces string) (control.Token, string, error) {
	if end != nil && !end.After(time.Now()) {
		return control.Token{}, "", control.ErrInvalid
	}
	if replaces != "" && end == nil {
		end = f.original.ExpiresAt
	}
	f.issued = control.Token{ID: "fresh", Label: label, Grants: grants, ExpiresAt: end, Replaces: replaces}
	return f.issued, "one-time-key", nil
}

func TestReportingAdminRotation(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=20")
	f := &reportingFixture{}
	s, err := OpenAdmin(config, "dev", "test", f, func(_ context.Context, v string) bool { return v == "test" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(t.Context())
	request := func(method, path, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/v1/admin/tokens"+path, strings.NewReader(body))
		r.Header.Set("X-MLC-Admin-Assertion", "test")
		r.Header.Set("X-MLC-Request", "console")
		r.Header.Set("Content-Type", "application/json")
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		if want != 201 && strings.Contains(w.Body.String(), "one-time-key") {
			t.Fatal("response leaked key")
		}
		return w.Body.String()
	}
	inventory := func() tokenInfo {
		t.Helper()
		body := request("GET", "", "", 200)
		if strings.Contains(body, "generation") || strings.Contains(body, "digest") || strings.Contains(body, "revision") {
			t.Fatal("private metadata listed")
		}
		var result struct{ Tokens []tokenInfo }
		if err := json.Unmarshal([]byte(body), &result); err != nil || len(result.Tokens) != 1 {
			t.Fatal("malformed inventory", err)
		}
		return result.Tokens[0]
	}
	f.dataset = control.Dataset{ID: "sales", ConnectionID: "demo", Database: "analytics", Collection: "orders", SourceGeneration: s.connections["demo"].generation, Revision: "v1", Pipeline: []byte("[]"), Fields: []engine.Field{{Name: "amount", Type: "NUMBER"}, {Name: "region", Type: "TEXT"}}}
	const scopes = `[{"connectionId":"demo","database":"analytics","collection":"orders"},{"datasetId":"sales","fields":["amount","region"]}]`
	c, err := s.record(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	reviewed := strings.NewReplacer(`"connectionId":`, `"grantRevision":"`+sourceGrantRevision(c)+`","connectionId":`, `"datasetId":`, `"grantRevision":"`+datasetGrantRevision(c, f.dataset)+`","datasetId":`).Replace(scopes)
	original := `{"label":"Reports","grants":` + reviewed + `}`
	request("POST", "", original, 201)
	if f.issued.ExpiresAt != nil {
		t.Fatal("legacy creation must allow no expiry")
	}
	f.original = f.issued
	f.original.ID = "old"
	const expiry = `{"expiresAt":"2099-12-01T22:00:00Z"}`
	request("POST", "", strings.TrimSuffix(original, "}")+`,"expiresAt":"2000-01-01T00:00:00Z"}`, 400)
	request("POST", "", strings.TrimSuffix(original, "}")+`,`+expiry[1:], 201)
	if f.issued.ExpiresAt == nil {
		t.Fatal("new key omitted expiry")
	}
	request("PUT", "/old", `{}`, 400)
	request("PUT", "/old", expiry, 204)
	info := inventory()
	if info.ExpiresAt == nil || len(info.StaleGrants) != 0 || info.Approval != "" {
		t.Fatal("incorrect initial metadata")
	}
	request("POST", "/missing/rotate", "{}", 404)
	request("POST", "/old/rotate", "null", 400)
	request("POST", "/old/rotate", `{"grants":[]}`, 400)
	body := request("POST", "/old/rotate", "{}", 201)
	if !strings.Contains(body, `"replaces":"old"`) || !strings.Contains(body, "one-time-key") || f.issued.Label != "Reports" || !reflect.DeepEqual(f.issued.Grants, f.original.Grants) || f.issued.ExpiresAt == nil || f.original.Revoked {
		t.Fatal("rotation lost overlap or altered scope")
	}
	f.dataset.Revision = "v2"
	f.dataset.Fields[1].Name = "private"
	info = inventory()
	if len(info.StaleGrants) != 1 || info.StaleGrants[0].DatasetID != "sales" || info.Approval == "" {
		t.Fatal("missing stale grant or approval fingerprint")
	}
	request("POST", "/old/rotate", "{}", 409)
	request("POST", "/old/rotate", `{"grants":`+scopes+`}`, 409)
	approve := func(fingerprint, field string) string {
		return `{"label":"Narrow","approval":"` + fingerprint + `","grants":[{"datasetId":"sales","fields":["` + field + `"]}]}`
	}
	request("POST", "/old/rotate", approve(info.Approval, "private"), 400)
	request("POST", "/old/rotate", approve(info.Approval, "region"), 400)
	request("POST", "/old/rotate", approve(info.Approval, "amount"), 201)
	if len(f.issued.Grants) != 1 || f.issued.Grants[0].Generation != "v2" || f.issued.Label != "Narrow" || !reflect.DeepEqual(f.issued.Grants[0].Fields, []string{"amount"}) {
		t.Fatal("stale replacement expanded scope")
	}
	f.dataset.Revision = "v3"
	request("POST", "/old/rotate", approve(info.Approval, "amount"), 409)
	info = inventory()
	f.newRevision = "v4"
	request("POST", "/old/rotate", approve(info.Approval, "amount"), 409)
	f.original.Revoked = true
	request("POST", "/old/rotate", "{}", 409)
	f.original.Revoked = false
	end := time.Now().Add(-time.Hour)
	f.original.ExpiresAt = &end
	request("POST", "/old/rotate", expiry, 409)
}

func TestReportingApprovalTracksAllowlist(t *testing.T) {
	sources := map[string]control.Connection{"shop": {ID: "shop", Generation: "origin", Databases: map[string][]string{"analytics": {"orders"}}}}
	token := control.Token{ID: "old", Grants: []control.Grant{
		{ConnectionID: "shop", Generation: "origin", Database: "analytics", Collection: "orders"},
		{ConnectionID: "shop", Generation: "origin", Database: "analytics", Collection: "regions"},
	}}
	before := reportingInfo(token, sources, nil)
	sources["shop"].Databases["analytics"] = []string{"regions"}
	after := reportingInfo(token, sources, nil)
	if before.Approval == "" || before.Approval == after.Approval {
		t.Fatal("review survived a bootstrap allowlist change")
	}
}
