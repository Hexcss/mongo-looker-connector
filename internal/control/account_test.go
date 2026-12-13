package control

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGeneratedAccount(t *testing.T) {
	a, p, err := NewAccount(" Editor@Example.com ", RoleEditor, false)
	if err != nil || a.Email != "editor@example.com" || len(a.ID) != 64 || !a.MustChangePassword || !a.PasswordMatches(p) {
		t.Fatal("account creation failed", err)
	}
	doc, _ := json.Marshal(a)
	if strings.Contains(string(doc), base64.StdEncoding.EncodeToString(a.PasswordHash)) || strings.Contains(strings.ToLower(string(doc)), "passwordhash") {
		t.Fatal("private fields in API response")
	}
	if !strings.Contains(string(doc), `"revision":"`+a.Revision+`"`) || a.Revision == "" {
		t.Fatal("account revision missing")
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
	if signed, err := store.SessionAccount(ctx, fresh); err != nil || !signed.MustChangePassword || signed.TemporaryPasswordExpiresAt == nil || !signed.TemporaryPasswordExpiresAt.Equal(*a.TemporaryPasswordExpiresAt) {
		t.Fatal("new session did not require rotation", err)
	}
}

func TestTemporaryPasswordDeadline(t *testing.T) {
	before := time.Now().UTC().Truncate(time.Millisecond)
	a, password, err := NewAccount("owner@example.invalid", RoleOwner, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.TemporaryPasswordExpiresAt == nil || a.TemporaryPasswordExpiresAt.Before(before.Add(24*time.Hour)) || a.TemporaryPasswordExpiresAt.After(time.Now().Add(24*time.Hour)) {
		t.Fatal("initial password must expire in 24 hours")
	}
	past := time.Now().Add(-time.Minute)
	for _, end := range []*time.Time{nil, &past} {
		a.TemporaryPasswordExpiresAt = end
		if a.PasswordMatches(password) {
			t.Fatal("accepted temporary password past its deadline or without one")
		}
	}
	if err := a.SetPassword("new temporary password", true); err != nil || !a.PasswordMatches("new temporary password") {
		t.Fatal("failed to restore temporary access", err)
	}
	if err := a.SetPassword("new permanent password", false); err != nil || !a.PasswordMatches("new permanent password") || a.TemporaryPasswordExpiresAt != nil {
		t.Fatal("failed to activate account", err)
	}
}

func checkConcurrentOwnerEdits(t *testing.T, ctx context.Context, store TeamStore) {
	t.Helper()
	member, _, err := NewAccount("offboarding@example.invalid", RoleViewer, false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Millisecond)
	member.TemporaryPasswordExpiresAt = &deadline
	if err := store.CreateAccount(ctx, member); err != nil {
		t.Fatal(err)
	}
	raw, end, err := store.MintAccountSession(ctx, member)
	if err != nil || !end.Equal(deadline) {
		t.Fatal("activation session must stop at deadline", err)
	}
	first, err := store.Account(ctx, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Account(ctx, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.Disabled = true
	first.Revision = "disabled-revision"
	if err := store.UpdateAccount(ctx, first, member.Revision); err != nil {
		t.Fatal(err)
	}
	second.Role = RoleEditor
	second.Revision = "editor-revision"
	if err := store.UpdateAccount(ctx, second, member.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale role edit", err)
	}
	if err := second.SetPassword("stale reset password", true); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateAccount(ctx, second, member.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale password reset", err)
	}
	current, err := store.Account(ctx, member.ID)
	if err != nil || !current.Disabled || current.Revision != first.Revision || current.Role != RoleViewer {
		t.Fatal("stale update reversed disablement", err)
	}
	if _, err := store.SessionAccount(ctx, raw); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("old session still usable", err)
	}
}
