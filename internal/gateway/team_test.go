package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"golang.org/x/crypto/bcrypt"
)

type teamFixture struct {
	loginStore
	accounts map[string]control.Account
	sessions map[string]control.Account
}

func (f *teamFixture) Account(_ context.Context, id string) (control.Account, error) {
	a, ok := f.accounts[id]
	if !ok {
		return a, control.ErrNotFound
	}
	return a, nil
}
func (f *teamFixture) Accounts(context.Context) ([]control.Account, error) {
	var accounts []control.Account
	for _, a := range f.accounts {
		accounts = append(accounts, a)
	}
	return accounts, nil
}
func (f *teamFixture) CreateAccount(_ context.Context, a control.Account) error {
	if _, ok := f.accounts[a.ID]; ok {
		return control.ErrConflict
	}
	f.accounts[a.ID] = a
	return nil
}
func (f *teamFixture) BootstrapAccount(ctx context.Context, a control.Account) error {
	for _, existing := range f.accounts {
		if existing.Primary {
			return control.ErrConflict
		}
	}
	return f.CreateAccount(ctx, a)
}
func (f *teamFixture) UpdateAccount(ctx context.Context, a control.Account, old string) error {
	current, err := f.Account(ctx, a.ID)
	if err != nil {
		return err
	}
	if current.Revision != old {
		return control.ErrConflict
	}
	f.accounts[a.ID] = a
	return nil
}
func (f *teamFixture) MintAccountSession(_ context.Context, a control.Account) (string, time.Time, error) {
	key := strings.Repeat(string(rune('a'+len(f.sessions))), 43)
	f.sessions[key] = a
	return key, time.Now().Add(time.Hour), nil
}
func (f *teamFixture) SessionAccount(ctx context.Context, key string) (control.Account, error) {
	a, ok := f.sessions[key]
	if !ok {
		return a, control.ErrUnauthorized
	}
	current, err := f.Account(ctx, a.ID)
	if err != nil || current.Revision != a.Revision || current.Disabled {
		return control.Account{}, control.ErrUnauthorized
	}
	return current, nil
}

func TestTeamAccountsAndRevocation(t *testing.T) {
	catalog := &datasetTestCatalog{dataset: control.Dataset{ID: "sales", ConnectionID: "sensitive-source", Database: "internal", Collection: "orders", Pipeline: []byte(`[{"$limit":10}]`)}}
	s, err := OpenAdmin("", "v", "r", catalog, func(_ context.Context, proof string) bool { return proof == "signed" }, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	team := &teamFixture{accounts: map[string]control.Account{}, sessions: map[string]control.Account{}}
	s.EnableHostedLogins(team)
	request := func(method, path, identity string, body any, status int) []byte {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, "/api/v1/"+path, &buf)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-MLC-Request", "console")
		if identity == "operator" {
			r.Header.Set("X-MLC-Admin-Assertion", "signed")
		} else if identity != "" {
			r.Header.Set("X-MLC-Hosted-Session", identity)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d", method, path, w.Code, status)
		}
		return w.Body.Bytes()
	}
	fields := func(raw []byte) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	post := func(path, identity string, body any, status int) []byte {
		return request("POST", path, identity, body, status)
	}
	login := func(email, password string, status int) string {
		reply := fields(post("hosted/login", "", map[string]string{"email": email, "password": password}, status))
		if status != 200 {
			return ""
		}
		return reply["session"].(string)
	}
	const email = "member@example.invalid"
	request("GET", "admin/users", "", nil, 401)
	post("admin/bootstrap-owner", "", map[string]string{"email": email}, 401)
	primary := fields(post("admin/bootstrap-owner", "operator", map[string]string{"email": "owner@example.invalid"}, 201))
	post("admin/bootstrap-owner", "operator", map[string]string{"email": "another@example.invalid"}, 409)
	temp := fields(post("admin/users", "operator", map[string]string{"email": email, "role": "viewer"}, 201))["temporaryPassword"].(string)
	session := login(email, temp, 200)
	if me := fields(request("GET", "admin/me", session, nil, 200)); me["mustChangePassword"] != true || me["role"] != "viewer" {
		t.Fatal("wrong initial account")
	}
	request("GET", "admin/datasets", session, nil, 403)
	newPassword := "a changed demo password"
	post("admin/password", session, map[string]string{"currentPassword": "incorrect", "newPassword": newPassword}, 403)
	post("admin/password", session, map[string]string{"currentPassword": temp, "newPassword": newPassword}, 204)
	request("GET", "admin/me", session, nil, 401)
	login(email, temp, 401)
	session = login(email, newPassword, 200)
	if got := string(request("GET", "admin/datasets", session, nil, 200)); got != `{"datasets":[{"id":"sales"}]}` {
		t.Fatalf("viewer inventory contained private metadata: %s", got)
	}
	for _, route := range []string{"admin/connections", "admin/tokens", "admin/users"} {
		request("GET", route, session, nil, 403)
	}
	post("admin/workspace/preview", session, map[string]string{}, 403)
	post("admin/workspace/explain", session, map[string]string{}, 403)
	id, _ := control.AccountID(email)
	memberPath := "admin/users/" + id
	current := fields(request("GET", "admin/me", session, nil, 200))["revision"]
	request("PUT", memberPath, "operator", map[string]any{"role": "editor", "disabled": false}, 400)
	post(memberPath+"/reset-password", "operator", map[string]string{}, 400)
	edited := fields(request("PUT", memberPath, "operator", map[string]any{"role": "editor", "disabled": false, "revision": current}, 200))["user"].(map[string]any)
	if edited["revision"] == current || edited["revision"] == "" || edited["revision"] == nil {
		t.Fatal("account edit did not return a fresh revision")
	}
	request("GET", "admin/datasets", session, nil, 401)
	session = login(email, newPassword, 200)
	request("GET", "admin/connections", session, nil, 200)
	post("admin/workspace/preview", session, map[string]string{}, 400)
	post("admin/workspace/explain", session, map[string]string{}, 400)
	post("admin/workspace/open", session, map[string]string{}, 400)
	request("GET", "admin/users", session, nil, 403)
	request("DELETE", "admin/datasets/sales", session, nil, 403)
	post("admin/tokens", session, map[string]string{}, 403)
	result := fields(post(memberPath+"/reset-password", "operator", map[string]any{"revision": edited["revision"]}, 200))
	reset := result["temporaryPassword"].(string)
	beforeDisable := result["user"].(map[string]any)["revision"]
	if result["user"].(map[string]any)["temporaryPasswordExpiresAt"] == nil {
		t.Fatal("reset response omitted activation deadline")
	}
	request("GET", "admin/datasets", session, nil, 401)
	session = login(email, reset, 200)
	// A second owner is still looking at the pre-disablement form.
	secondOwner := control.Account{ID: strings.Repeat("b", 64), Role: control.RoleOwner, Revision: "other-owner"}
	team.accounts[secondOwner.ID] = secondOwner
	secondSession, _, _ := team.MintAccountSession(t.Context(), secondOwner)
	request("PUT", memberPath, "operator", map[string]any{"role": "editor", "disabled": true, "revision": beforeDisable}, 200)
	request("PUT", memberPath, secondSession, map[string]any{"role": "viewer", "disabled": false, "revision": beforeDisable}, 409)
	request("PUT", memberPath, secondSession, map[string]any{"role": "editor", "disabled": true, "revision": beforeDisable}, 409)
	if stale := post(memberPath+"/reset-password", secondSession, map[string]any{"revision": beforeDisable}, 409); bytes.Contains(stale, []byte("temporaryPassword")) {
		t.Fatal("stale reset returned a password")
	}
	if a := team.accounts[id]; !a.Disabled || a.Role != "editor" || !a.PasswordMatches(reset) {
		t.Fatal("stale changes overwrote the disabled account")
	}
	request("GET", "admin/me", session, nil, 401)
	login(email, reset, 401)
	ownerID := primary["user"].(map[string]any)["id"].(string)
	request("PUT", "admin/users/"+ownerID, "operator", map[string]any{"role": "viewer", "disabled": false, "revision": primary["user"].(map[string]any)["revision"]}, 403)

	// The production recovery helper finds the primary account, then resets
	// exactly the revision it read with the temporary operator assertion.
	const ownerEmail = "owner@example.invalid"
	oldPassword := primary["temporaryPassword"].(string)
	oldSession := login(ownerEmail, oldPassword, 200)
	users := fields(request("GET", "admin/users", "operator", nil, 200))["users"].([]any)
	var reviewed string
	for _, raw := range users {
		user := raw.(map[string]any)
		if user["primary"] == true {
			if reviewed != "" || user["email"] != ownerEmail || user["id"] != ownerID ||
				user["role"] != "owner" || user["disabled"] != false {
				t.Fatal("invalid primary owner in operator inventory")
			}
			reviewed = user["revision"].(string)
		}
	}
	if reviewed == "" {
		t.Fatal("missing primary owner revision")
	}
	resetPath := "admin/users/" + ownerID + "/reset-password"
	body := map[string]string{"revision": reviewed}
	post(resetPath, secondSession, body, 403)
	recovered := fields(post(resetPath, "operator", body, 200))
	if user := recovered["user"].(map[string]any); user["id"] != ownerID || user["revision"] == reviewed ||
		user["mustChangePassword"] != true || user["temporaryPasswordExpiresAt"] == nil {
		t.Fatal("expected a fresh temporary password for the same primary owner")
	}
	post(resetPath, "operator", body, 409)
	request("GET", "admin/me", oldSession, nil, 401)
	login(ownerEmail, oldPassword, 401)
	newSession := login(ownerEmail, recovered["temporaryPassword"].(string), 200)
	request("GET", "admin/users", newSession, nil, 403)
	request("GET", "admin/users", secondSession, nil, 200)
}

func TestLoginThrottle(t *testing.T) {
	s, err := OpenAdmin("", "v", "r", testCatalog{}, nil, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	s.EnableHostedLogins(&teamFixture{})
	for i := range 9 {
		r := httptest.NewRequest("POST", "/api/v1/hosted/login", strings.NewReader(`{"email":"absent@example.invalid","password":"`+strings.Repeat("x", 73)+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if (i < 8 && w.Code != 401) || (i == 8 && (w.Code != 429 || w.Header().Get("Retry-After") == "")) {
			t.Fatal("unexpected login throttle", i, w.Code)
		}
	}
}

func TestDistinctAccountLoginBudgets(t *testing.T) {
	s, err := OpenAdmin("", "v", "r", testCatalog{}, nil, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	s.EnableHostedLogins(&teamFixture{})
	for i := range 24 {
		body := fmt.Sprintf(`{"email":"member%d@example.invalid","password":"%s"}`, i, strings.Repeat("x", 73))
		r := httptest.NewRequest("POST", "/api/v1/hosted/login", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("account %d shared a preceding account's allowance: HTTP %d", i, w.Code)
		}
	}
}

func TestSuccessfulLoginsReleaseAccountAdmission(t *testing.T) {
	s, err := OpenAdmin("", "v", "r", testCatalog{}, nil, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	const email = "reviewer@example.invalid"
	const pass = "fixture-password"
	id, _ := control.AccountID(email)
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	team := &teamFixture{accounts: map[string]control.Account{id: {ID: id, Email: email, Role: control.RoleEditor, PasswordHash: hash}}, sessions: map[string]control.Account{}}
	s.EnableHostedLogins(team)
	for i := range 10 {
		req := httptest.NewRequest("POST", "/api/v1/hosted/login", strings.NewReader(`{"email":"`+email+`","password":"`+pass+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("legitimate login %d received %d", i, w.Code)
		}
	}
}
