package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestReportingReplacementScope(t *testing.T) {
	old := Token{Grants: []Grant{
		{ConnectionID: DatasetConnection, Database: DatasetDatabase, Collection: "sales", Fields: []string{"count", "amount"}, Generation: "first"},
		{ConnectionID: "shop", Database: "analytics", Collection: "orders", Generation: "origin"},
	}}
	current := old.Grants[0]
	current.Generation, current.Fields = "new", []string{"amount"}
	if !old.Covers([]Grant{current}) || !old.Covers(old.Grants) {
		t.Fatal("previous scope or narrower scope rejected")
	}
	for _, extra := range []Grant{
		{ConnectionID: DatasetConnection, Database: DatasetDatabase, Collection: "sales", Fields: []string{"amount", "address"}},
		{ConnectionID: "shop", Database: "analytics", Collection: "people"},
		{ConnectionID: "shop", Database: "other", Collection: "orders"},
		{ConnectionID: "other", Database: "analytics", Collection: "orders"},
	} {
		if old.Covers([]Grant{current, extra}) {
			t.Fatal("scope expansion allowed")
		}
	}
}

func TestReportingExpiry(t *testing.T) {
	grant := Grant{ConnectionID: "shop", Database: "analytics", Collection: "orders", Generation: "origin"}
	end := time.Now().Add(time.Hour)
	row, key, err := newTokenRecord(reportPrefix, Token{Label: "demo", Grants: []Grant{grant}, ExpiresAt: &end}, time.Millisecond)
	if err != nil || !row.matches(key) || !row.ExpiresAt.Equal(end.UTC().Truncate(time.Millisecond)) {
		t.Fatal("invalid issued expiry", err)
	}
	if row.Active(*row.ExpiresAt) {
		t.Fatal("expiry must be exclusive")
	}
	end = time.Now().Add(-time.Hour)
	if _, key, err := newTokenRecord(reportPrefix, Token{Label: "demo", Grants: []Grant{grant}, ExpiresAt: &end}, time.Millisecond); !errors.Is(err, ErrInvalid) || key != "" {
		t.Fatal("issued expired credential", err)
	}
}

func TestMongoReportingRotation(t *testing.T) {
	_, s, _ := testCatalog(t)
	exerciseReportingRotation(t, s)
}

func TestFirestoreReportingRotation(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to test credentials")
	}
	db, err := firestore.NewClientWithDatabase(t.Context(), "mlc-test", fmt.Sprintf("reports-%x", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exerciseReportingRotation(t, &Store{db: db})
}

type reportingTestStore interface {
	Issue(context.Context, string, []Grant) (Token, string, error)
	IssueReportingToken(context.Context, string, []Grant, *time.Time, string) (Token, string, error)
	GetReportingToken(context.Context, string) (Token, error)
	SetReportingTokenExpiry(context.Context, string, time.Time) error
	SetMCPTokenExpiry(context.Context, string, time.Time) error
	Authenticate(context.Context, string) (Token, error)
	Revoke(context.Context, string) error
}

func exerciseReportingRotation(t *testing.T, s reportingTestStore) {
	t.Helper()
	ctx := t.Context()
	grants := []Grant{{ConnectionID: "shop", Database: "analytics", Collection: "orders", Generation: "origin"}}
	old, key, err := s.Issue(ctx, "legacy", grants)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetReportingToken(ctx, old.ID); err != nil || got.ExpiresAt != nil {
		t.Fatal("legacy key must remain undated", err)
	}
	end := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	if err := s.SetMCPTokenExpiry(ctx, old.ID, end); !errors.Is(err, ErrNotFound) {
		t.Fatal("changed key from a different audience", err)
	}
	if err := s.SetReportingTokenExpiry(ctx, old.ID, end); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Authenticate(ctx, key); err != nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(end) {
		t.Fatal("legacy key lost or expiry missing", err)
	}
	next, second, err := s.IssueReportingToken(ctx, "second", grants, nil, old.ID)
	if err != nil || next.Replaces != old.ID || next.ExpiresAt == nil || !next.ExpiresAt.Equal(end) || key == second {
		t.Fatal("rotation lost expiry or predecessor", err)
	}
	if got, err := s.GetReportingToken(ctx, next.ID); err != nil || !reflect.DeepEqual(got, next) {
		t.Fatal("replacement metadata missing", err)
	}
	if _, err := s.Authenticate(ctx, key); err != nil {
		t.Fatal("predecessor lost before explicit revocation", err)
	}
	if _, err := s.Authenticate(ctx, second); err != nil {
		t.Fatal("replacement unavailable", err)
	}
	if err := s.Revoke(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revocation ineffective", err)
	}
	if _, err := s.Authenticate(ctx, second); err != nil {
		t.Fatal("revocation affected new credential", err)
	}
	until := time.Now().Add(time.Second)
	if err := s.SetReportingTokenExpiry(ctx, next.ID, until); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(until))
	if _, err := s.Authenticate(ctx, second); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expired credential accepted", err)
	}
	for _, id := range []string{old.ID, next.ID} {
		if err := s.SetReportingTokenExpiry(ctx, id, end); !errors.Is(err, ErrConflict) {
			t.Fatal("resurrected inactive credential", err)
		}
		if _, secret, err := s.IssueReportingToken(ctx, "blocked", grants, &end, id); !errors.Is(err, ErrConflict) || secret != "" {
			t.Fatal("rotated inactive credential", err)
		}
	}
}

// Simulate an edit committing after the predecessor was read but before the
// replacement secret could be returned. No scheduling or timing assumptions.
type racingWriter struct {
	old     Token
	change  func()
	cleanup string
}

func (s *racingWriter) GetReportingToken(context.Context, string) (Token, error) { return s.old, nil }
func (s *racingWriter) issue(_ context.Context, _, _ string, next Token) (Token, string, error) {
	s.change()
	next.ID = "new"
	return next, "unreleased", nil
}
func (s *racingWriter) Revoke(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.cleanup = id
	return nil
}

func TestReportingRotationConcurrentChange(t *testing.T) {
	for _, test := range []string{"revocation", "expiry", "canceled"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &racingWriter{old: Token{ID: "old", Grants: []Grant{{ConnectionID: "shop", Database: "analytics", Collection: "orders", Generation: "origin"}}}}
			s.change = func() {
				if test == "expiry" {
					end := time.Now().Add(time.Hour)
					s.old.ExpiresAt = &end
				} else {
					s.old.Revoked = true
					if test == "canceled" {
						cancel()
					}
				}
			}
			next, key, err := issueReportingToken(ctx, s, Token{Label: "New", Replaces: s.old.ID, Grants: s.old.Grants})
			if !errors.Is(err, ErrConflict) || key != "" || next.ID != "" || s.cleanup != "new" {
				t.Fatal("racing rotation returned a credential or left a replacement active", err)
			}
		})
	}
}
