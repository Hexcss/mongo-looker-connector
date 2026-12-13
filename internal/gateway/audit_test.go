package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (testCatalog) BeginAudit(context.Context, control.AuditEvent) error  { return nil }
func (testCatalog) FinishAudit(context.Context, control.AuditEvent) error { return nil }

type auditFixture struct {
	catalog
	history             control.AuditHistory
	beginErr, finishErr error
}

func (f *auditFixture) BeginAudit(_ context.Context, e control.AuditEvent) error {
	if f.beginErr != nil {
		return f.beginErr
	}
	e.Outcome = "pending"
	f.history.Events = append([]control.AuditEvent{e}, f.history.Events...)
	return nil
}
func (f *auditFixture) FinishAudit(_ context.Context, e control.AuditEvent) error {
	if f.finishErr != nil {
		return f.finishErr
	}
	f.history.Events[0] = e
	return nil
}
func (f *auditFixture) AuditHistory(context.Context) (control.AuditHistory, error) {
	return f.history, nil
}
func (f *auditFixture) SetAuditRetention(_ context.Context, days int) error {
	if days < 1 || days > 365 {
		return control.ErrInvalid
	}
	f.history.RetentionDays = days
	return nil
}

func auditRequest(t *testing.T, s *Server, identity, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/admin/"+path, strings.NewReader(body))
	r.Header.Set("X-MLC-Request", "console")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(diagnostic.RequestID, "never-accept-caller-id")
	switch identity {
	case "signed", "forged":
		r.Header.Set("X-MLC-Admin-Assertion", identity)
	case "report":
		r.Header.Set("X-MLC-Token", "mlc_valid")
	case "":
	default:
		r.Header.Set("X-MLC-Hosted-Session", identity)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
	}
	return w
}

func TestAuditOwner(t *testing.T) {
	t.Setenv("GATEWAY_TEST_URI", "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=20")
	records := &reportingFixture{}
	records.tokens = map[string]control.Token{"mlc_valid": {ID: "report"}}
	f := &auditFixture{catalog: records, history: control.AuditHistory{RetentionDays: 90, Events: []control.AuditEvent{}}}
	s, err := OpenAdmin(config, "v", "r", f, func(_ context.Context, v string) bool { return v == "signed" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	team := &teamFixture{accounts: map[string]control.Account{}, sessions: map[string]control.Account{}}
	s.EnableHostedLogins(team)
	session := func(a control.Account) string {
		team.accounts[a.ID] = a
		key, _, err := team.MintAccountSession(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	owner := control.Account{ID: strings.Repeat("a2", 32), Email: "owner@example.invalid", Role: control.RoleOwner}
	target := control.Account{ID: strings.Repeat("b", 64), Email: "viewer@example.invalid", Role: control.RoleViewer, Revision: "first"}
	named, viewer := session(owner), session(target)
	editor := session(control.Account{ID: strings.Repeat("c", 64), Role: control.RoleEditor})
	pending := session(control.Account{ID: strings.Repeat("d", 64), Role: control.RoleOwner, MustChangePassword: true})
	for identity, code := range map[string]int{"": 401, "forged": 401, "report": 403, viewer: 403, editor: 403, pending: 403} {
		auditRequest(t, s, identity, "GET", "audit", "", code)
		auditRequest(t, s, identity, "PUT", "audit", `{"retentionDays":1}`, code)
	}
	initial := auditRequest(t, s, "signed", "GET", "audit", "", 200)
	if !strings.Contains(initial.Body.String(), `"events":[]`) {
		t.Fatal("empty history should be an array")
	}
	auditRequest(t, s, named, "PUT", "audit", `{"retentionDays":0}`, 400)
	auditRequest(t, s, named, "PUT", "audit", `{"retentionDays":21}`, 204)
	changed := auditRequest(t, s, named, "PUT", "users/"+target.ID, `{"role":"editor","disabled":false,"revision":"first"}`, 200)
	records.original = control.Token{ID: "old", Label: "confidential-label", Grants: []control.Grant{{ConnectionID: "demo", Database: "analytics", Collection: "orders", Generation: s.connections["demo"].generation}}}
	auditRequest(t, s, "signed", "POST", "tokens/old/rotate", `{"secret":"invalid-secret"}`, 400)
	rotated := auditRequest(t, s, "signed", "POST", "tokens/old/rotate", `{}`, 201)
	w := auditRequest(t, s, named, "GET", "audit", "", 200)
	for _, private := range []string{"@example.invalid", "confidential-label", "one-time-key", "invalid-secret", "never-accept-caller-id", "orders", named} {
		if strings.Contains(w.Body.String(), private) {
			t.Fatal("sensitive value in history")
		}
	}
	var h control.AuditHistory
	if err := json.Unmarshal(w.Body.Bytes(), &h); err != nil || h.RetentionDays != 21 || len(h.Events) != 5 {
		t.Fatal("unexpected audit history", err)
	}
	e := h.Events[0]
	if e.Action != "reporting.rotate" || e.ActorID != "operator" || e.ResourceID != "old" || e.Revision != "fresh" || e.Outcome != "success" || e.RequestID != rotated.Header().Get(diagnostic.RequestID) || e.Time.IsZero() {
		t.Fatal("missing reporting credential lineage")
	}
	e = h.Events[1]
	if e.Action != "reporting.rotate" || e.Outcome != "failure" || e.ResourceID != "" || e.Revision != "" {
		t.Fatal("unsafe or missing failure record")
	}
	e = h.Events[2]
	if e.Action != "user.update" || e.ActorID != owner.ID || e.ResourceID != target.ID || e.Revision == "" || e.Revision != team.accounts[target.ID].Revision || e.Outcome != "success" || e.RequestID != changed.Header().Get(diagnostic.RequestID) {
		t.Fatal("role change lost actor, revision or correlation")
	}
	if h.Events[3].Action != "audit.retention" || h.Events[3].Outcome != "success" || h.Events[4].Outcome != "failure" {
		t.Fatal("retention changes must be audited")
	}
}

func TestAuditUnavailable(t *testing.T) {
	f := &auditFixture{catalog: testCatalog{}, history: control.AuditHistory{RetentionDays: 90}, beginErr: errors.New("private catalog detail")}
	s, err := OpenAdmin("", "v", "r", f, func(_ context.Context, v string) bool { return v == "signed" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	w := auditRequest(t, s, "signed", "PUT", "audit", `{"retentionDays":2}`, 503)
	if strings.Contains(w.Body.String(), "private") || f.history.RetentionDays != 90 {
		t.Fatal("audit outage leaked details or allowed a change")
	}
	f.finishErr, f.beginErr = f.beginErr, nil
	auditRequest(t, s, "signed", "PUT", "audit", `{"retentionDays":2}`, 204)
	if f.history.RetentionDays != 2 || len(f.history.Events) != 1 || f.history.Events[0].Outcome != "pending" {
		t.Fatal("committed change should retain pending record")
	}
}

type auditPublisher struct{ *mcpQueryFixture }

func (p auditPublisher) SaveDataset(_ context.Context, d control.Dataset) (control.Dataset, error) {
	d.Revision = "published"
	p.dataset = d
	return d, nil
}

func (p auditPublisher) RevokeMCPToken(_ context.Context, id string) error {
	if id != p.credential.ID {
		return control.ErrNotFound
	}
	p.err = control.ErrUnauthorized
	return nil
}

func TestAuditMCPAttributionSurvivesRevocation(t *testing.T) {
	batch := func(doc bson.M) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "sales.orders", "firstBatch": bson.A{doc}}}}
	}
	s, p := mcpTestGateway(t, batch(bson.M{"amount": 124676438245}), batch(bson.M{"c0": 124676438245}))
	p.credential.AllowPublish = true
	f := &auditFixture{catalog: auditPublisher{p}}
	s.admin.store = f
	headers := http.Header{"Authorization": {"Bearer " + testMCPKey}}
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"publish_dataset","arguments":{"id":"sales-report","connectionId":"demo","database":"sales","collection":"orders","pipeline":[{"$limit":1}],"fields":["amount"]}}}`
	w := mcpPost(s, call, headers)
	if w.Code != 200 || p.dataset.ID != "sales-report" {
		t.Fatal("MCP publication failed", w.Code)
	}
	auditRequest(t, s, "signed", "DELETE", "mcp/tokens/agent", "", 204)
	if got := mcpPost(s, call, headers); got.Code != 401 {
		t.Fatal("revoked publisher could retry")
	}
	history := auditRequest(t, s, "signed", "GET", "audit", "", 200)
	for _, raw := range []string{testMCPKey, "$limit", "amount", "124676438245", "orders"} {
		if strings.Contains(history.Body.String(), raw) {
			t.Fatal("unexpected credential, pipeline or row data in history")
		}
	}
	var h control.AuditHistory
	if err := json.Unmarshal(history.Body.Bytes(), &h); err != nil || len(h.Events) != 2 {
		t.Fatal("expected publish and revoke only", err)
	}
	revoke, publish := h.Events[0], h.Events[1]
	if revoke.Action != "mcp.revoke" || revoke.ResourceID != "agent" || publish.ActorID != revoke.ResourceID || publish.Outcome != "success" || publish.Action != "mcp.publish" || publish.ResourceID != p.dataset.ID || publish.Revision != p.dataset.Revision || publish.RequestID != w.Header().Get(diagnostic.RequestID) {
		t.Fatal("lost agent publication attribution after revoke")
	}
}
