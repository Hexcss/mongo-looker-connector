package control

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestMCPCredentialBoundaries(t *testing.T) {
	grant := Grant{ConnectionID: "demo", Database: "analytics", Collection: "orders", Generation: "one"}
	row, raw, err := newTokenRecord(mcpPrefix, Token{Label: "test", Grants: []Grant{grant}, AllowDrafts: true}, time.Millisecond)
	if err != nil || bearerID(reportPrefix, raw) != "" || bearerID(mcpPrefix, raw) != row.ID {
		t.Fatalf("unexpected MCP key or token audience: %v", err)
	}
	end := time.Now().Add(time.Hour)
	row.ExpiresAt = &end
	if !row.matches(raw) {
		t.Fatal("fresh token rejected")
	}
	end = time.Now()
	if row.matches(raw) {
		t.Fatal("expired token accepted")
	}
	row.Revoked = true
	end = end.Add(time.Hour)
	if row.matches(raw) {
		t.Fatal("revoked token accepted")
	}
	dataset := Grant{ConnectionID: DatasetConnection, Database: DatasetDatabase, Collection: "sales", Generation: "one", Fields: []string{"orders"}}
	if _, _, err := newTokenRecord(mcpPrefix, Token{Label: "test", Grants: []Grant{dataset}, AllowDrafts: true}, time.Millisecond); !errors.Is(err, ErrInvalid) {
		t.Fatal("dataset-only key could author raw drafts", err)
	}
	if _, _, err := newTokenRecord(mcpPrefix, Token{Label: "test", Grants: []Grant{dataset}, AllowPublish: true}, time.Millisecond); !errors.Is(err, ErrInvalid) {
		t.Fatal("dataset-only key could publish", err)
	}
	if _, _, err := newTokenRecord(reportPrefix, Token{Label: "test", Grants: []Grant{grant}, AllowDrafts: true}, time.Millisecond); !errors.Is(err, ErrInvalid) {
		t.Fatal("reporting key could author drafts", err)
	}
}

type testedMCPStore interface {
	MCPStore
	Authenticate(context.Context, string) (Token, error)
}

func exerciseMCPCatalog(t *testing.T, ctx context.Context, s testedMCPStore, reportRaw string) {
	t.Helper()
	grants := []Grant{{ConnectionID: "demo", Database: "analytics", Collection: "orders", Generation: "one"}}
	end := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	if enabled, err := s.MCPEnabled(ctx); enabled || err != nil {
		t.Fatal("new installations must default to disabled", err)
	}
	if _, _, err := s.IssueMCPToken(ctx, "agent", grants, end, false, false); !errors.Is(err, ErrMCPDisabled) {
		t.Fatal("issued while disabled", err)
	}
	if err := s.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.IssueMCPToken(ctx, "agent", grants, time.Time{}, false, false); !errors.Is(err, ErrInvalid) {
		t.Fatal("issued without expiration", err)
	}
	token, key, err := s.IssueMCPToken(ctx, "agent", grants, end, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("MCP key accepted for reporting", err)
	}
	if _, err := s.AuthenticateMCP(ctx, reportRaw); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("reporting key accepted for MCP", err)
	}
	if tkn, err := s.AuthenticateMCP(ctx, key); err != nil || !tkn.MCP || !tkn.AllowDrafts || !tkn.AllowPublish || !reflect.DeepEqual(tkn.Grants, grants) || tkn.ID != token.ID {
		t.Fatal("MCP identity lost grant or draft permission", err)
	}
	if err := s.SetMCPEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateMCP(ctx, key); !errors.Is(err, ErrMCPDisabled) {
		t.Fatal("key accepted while disabled", err)
	}
	if _, err := s.Authenticate(ctx, reportRaw); err != nil {
		t.Fatal("switch disrupted reporting", err)
	}
	if err := s.SetMCPEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	end = end.Add(time.Hour)
	if err := s.SetMCPTokenExpiry(ctx, token.ID, end); err != nil {
		t.Fatal(err)
	}
	if list, err := s.MCPTokens(ctx); err != nil || len(list) != 1 || list[0].ExpiresAt == nil || !list[0].ExpiresAt.Equal(end) {
		t.Fatal("wrong MCP token inventory or expiration", err)
	}
	if err := s.RevokeMCPToken(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMCPTokenExpiry(ctx, token.ID, end); !errors.Is(err, ErrConflict) {
		t.Fatal("renewed a revoked token", err)
	}
	if _, err := s.AuthenticateMCP(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked token accepted", err)
	}
	end = time.Now().Add(time.Second)
	expiring, key, err := s.IssueMCPToken(ctx, "expires", grants, end, false, false)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(end))
	if _, err := s.AuthenticateMCP(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expired token accepted", err)
	}
	if err := s.SetMCPTokenExpiry(ctx, expiring.ID, end.Add(time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatal("expired token reactivated", err)
	}
}
