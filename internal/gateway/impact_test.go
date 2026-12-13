package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

type impactStore struct {
	testCatalog
	source  control.Connection
	dataset control.Dataset
}

func (f impactStore) Connections(context.Context) ([]control.Connection, error) {
	return []control.Connection{f.source}, nil
}
func (f impactStore) Datasets(context.Context) ([]control.Dataset, error) {
	return []control.Dataset{f.dataset}, nil
}
func (f impactStore) Tokens(context.Context) ([]control.Token, error) {
	expired := time.Now().Add(-time.Hour)
	grants := f.token.Grants
	return []control.Token{{ID: "one", Label: "shared", Grants: grants}, {Label: "expired", Grants: grants, ExpiresAt: &expired}, {Label: "revoked", Grants: grants, Revoked: true}}, nil
}
func (f impactStore) MCPTokens(context.Context) ([]control.Token, error) {
	end := time.Now().Add(time.Hour)
	stale := f.token.Grants[0]
	stale.Generation = "stale"
	return []control.Token{{Label: "agent", ExpiresAt: &end, Grants: []control.Grant{stale}}}, nil
}

func TestChangeImpact(t *testing.T) {
	f := impactStore{
		source: control.Connection{ID: "reports", Generation: "private-generation", Revision: "v1", Databases: map[string][]string{"sales": {"orders"}, "refs": {"zones"}}},
		dataset: control.Dataset{ID: "daily", Revision: "d1", ConnectionID: "reports", SourceGeneration: "private-generation", Database: "sales", Collection: "orders",
			Pipeline: json.RawMessage(`[{"$lookup":{"from":{"db":"refs","coll":"zones"},"localField":"region","foreignField":"code","as":"zones"}}]`),
			Fields:   []engine.Field{{Name: "amount", Type: "NUMBER"}, {Name: "region", Type: "TEXT"}}},
	}
	f.token.Grants = []control.Grant{{ConnectionID: control.DatasetConnection, Database: control.DatasetDatabase, Collection: "daily", Generation: "d1", Fields: []string{"amount"}}, {ConnectionID: "reports", Generation: "private-generation", Database: "sales", Collection: "orders"}}
	const update = `{"dataset":{"id":"daily","revision":"d1","connectionId":"reports","database":"sales","collection":"orders","pipeline":[],"fields":[{"name":"amount","type":"TEXT"},{"name":"count","type":"NUMBER"}]}}`
	const removeJoin = `{"connection":{"id":"reports","revision":"v1","databases":{"sales":["orders"]}}}`
	const deleteDataset = `{"dataset":{"id":"daily","revision":"d1"},"delete":true}`
	const restoreJoin = `{"connection":{"id":"reports","revision":"v1","databases":{"sales":["orders"],"refs":["zones"]}}}`
	check := func(body, role string, status int, want ...string) {
		t.Helper()
		srv := Server{admin: &administration{store: f}}
		r := httptest.NewRequest("POST", "/api/v1/admin/impact", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if req, ok := administrativeRequest(w, r, control.Account{Role: role}); ok {
			srv.changeImpact(w, req)
		}
		got := w.Body.String()
		if w.Code != status {
			t.Fatalf("expected %d, got %d: %s", status, w.Code, got)
		}
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Errorf("missing %s: %s", part, got)
			}
		}
		for _, part := range []string{"private-generation", "expired", "revoked", "$lookup"} {
			if strings.Contains(got, part) {
				t.Errorf("leaked %q", part)
			}
		}
	}
	check(update, control.RoleOwner, 200, `"status":"republish"`, `"reports/refs/zones"`, `"name":"amount","before":"NUMBER","after":"TEXT"`, `"name":"region","before":"TEXT"}`, `"name":"count","after":"NUMBER"`, `"status":"invalidated","partial":true`, `"status":"raw"`, `"tokenId":"one","rawAccess":true`, `"kind":"mcp","label":"agent","target":"daily","status":"stale"`)
	check(removeJoin, control.RoleOwner, 200, `"status":"unavailable"`, `"status":"invalidated","partial":true`)
	check(deleteDataset, control.RoleOwner, 200, `"status":"delete"`, `"status":"invalidated"`)
	check(`{"connection":{"id":"reports","revision":"v1"},"delete":true}`, control.RoleOwner, 200, `"status":"invalidated","partial":false`)
	check(strings.Replace(restoreJoin, `"revision"`, `"rotateCredential":true,"revision"`, 1), control.RoleOwner, 200, `"status":"unavailable"`, `"target":"reports/sales/orders","status":"invalidated"`)
	check(strings.Replace(update, "d1", "d0", 1), control.RoleOwner, 409)
	check(strings.Replace(removeJoin, "v1", "v0", 1), control.RoleOwner, 409)
	check(`{"connection":{"id":"reports","uri":"redacted"}}`, control.RoleOwner, 400)
	check(`{"connection":{},"dataset":{}}`, control.RoleOwner, 400)
	check(update, control.RoleEditor, 200, `"grants":[]`, `"redacted":true`)
	check(removeJoin, control.RoleEditor, 403)
	check(deleteDataset, control.RoleEditor, 403)
	check(update, control.RoleViewer, 403)
	f.source.Databases = map[string][]string{"sales": {"orders"}}
	check(restoreJoin, control.RoleOwner, 200, `"status":"restored"`, `"target":"daily","status":"restored"`)
}
