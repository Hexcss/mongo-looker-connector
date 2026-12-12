package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestGeneratedAccount(t *testing.T) {
	a, p, err := NewAccount(" Editor@Example.com ", RoleEditor, false)
	if err != nil || a.Email != "editor@example.com" || len(a.ID) != 64 || !a.MustChangePassword || !a.PasswordMatches(p) {
		t.Fatal("account creation failed", err)
	}
	doc, _ := json.Marshal(a)
	if strings.Contains(string(doc), string(a.PasswordHash)) || strings.Contains(string(doc), "PasswordHash") || strings.Contains(string(doc), a.Revision) {
		t.Fatal("private fields in API response")
	}
	if a.PasswordMatches("wrong") {
		t.Fatal("accepted incorrect password")
	}
	if err := a.SetPassword(strings.Repeat("x", 73), false); err == nil {
		t.Fatal("accepted oversized password")
	}
	if _, _, err := NewAccount("display <editor@example.com>", RoleEditor, false); err == nil {
		t.Fatal("accepted display name")
	}
}

// Exercise the owner reset path against an actual catalog. The normal password
// change path is also exercised by both catalog integration suites.
func checkResetRevokesSessions(t *testing.T, ctx context.Context, store TeamStore, a *Account) {
	t.Helper()
	raw, _, err := store.MintAccountSession(ctx, *a)
	if err != nil {
		t.Fatal(err)
	}
	previous := a.Revision
	if err := a.SetPassword("temporary reset fixture", true); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateAccount(ctx, *a, previous); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SessionAccount(ctx, raw); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("reset left an existing session usable", err)
	}
	fresh, _, err := store.MintAccountSession(ctx, *a)
	if err != nil {
		t.Fatal(err)
	}
	if signed, err := store.SessionAccount(ctx, fresh); err != nil || !signed.MustChangePassword {
		t.Fatal("new session did not require rotation", err)
	}
}
