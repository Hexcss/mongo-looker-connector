package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestMongoAudit(t *testing.T) {
	_, s, _ := testCatalog(t)
	exerciseAudit(t, s)
}

func TestFirestoreAudit(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to test audit history")
	}
	db, err := firestore.NewClientWithDatabase(t.Context(), "mlc-test", fmt.Sprintf("audit-%x", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exerciseAudit(t, &Store{db: db})
}

func exerciseAudit(t *testing.T, s AuditStore) {
	t.Helper()
	ctx := t.Context()
	history := func(wantDays, n int) []AuditEvent {
		t.Helper()
		h, err := s.AuditHistory(ctx)
		if err != nil || h.RetentionDays != wantDays || h.Events == nil || len(h.Events) != n {
			t.Fatalf("audit history: %d days, %d events, %v", h.RetentionDays, len(h.Events), err)
		}
		wire, err := json.Marshal(h)
		if err != nil || strings.Contains(string(wire), "expiresAt") {
			t.Fatal("unexpected audit serialization", err)
		}
		return h.Events
	}
	history(90, 0)
	for _, days := range []int{0, -1, 366} {
		if !errors.Is(s.SetAuditRetention(ctx, days), ErrInvalid) {
			t.Fatalf("retention accepted %d", days)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	e := AuditEvent{RequestID: strings.Repeat("a", 32), Time: now.Add(-48 * time.Hour), ActorID: "operator", Action: "reporting.rotate"}
	if err := s.BeginAudit(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginAudit(ctx, e); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate audit event: %v", err)
	}
	first := history(90, 1)[0]
	if first.Outcome != "pending" || first.ActorID != e.ActorID || first.Action != e.Action || !first.ExpiresAt.Equal(e.Time.Add(90*24*time.Hour)) {
		t.Fatal("pending audit event is incomplete")
	}
	e.ResourceID, e.Revision, e.Outcome = "old", "replacement", "success"
	if err := s.FinishAudit(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishAudit(ctx, AuditEvent{RequestID: e.RequestID, Outcome: "failure", ResourceID: "unexpected-secret"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("failure metadata accepted", err)
	}
	e.Outcome, e.ResourceID, e.Revision = "failure", "", ""
	if err := s.FinishAudit(ctx, e); !errors.Is(err, ErrConflict) {
		t.Fatalf("rewrote a completed audit record: %v", err)
	}
	if err := s.SetAuditRetention(ctx, 1); err != nil {
		t.Fatal(err)
	}
	expired := AuditEvent{RequestID: strings.Repeat("b", 32), Time: now.Add(-36 * time.Hour), ActorID: "operator", Action: "reporting.rotate"}
	if err := s.BeginAudit(ctx, expired); err != nil {
		t.Fatal(err)
	}
	// A shorter retention takes effect on new events only. Even before the
	// database TTL sweeper runs, expired events must never be readable.
	got := history(1, 1)[0]
	if got.RequestID != e.RequestID || got.ResourceID != "old" || got.Revision != "replacement" || got.Outcome != "success" {
		t.Fatal("lost credential lineage")
	}
	if err := s.SetAuditRetention(ctx, 365); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 100; i++ {
		pending := AuditEvent{RequestID: fmt.Sprintf("%032x", i), Time: now.Add(time.Duration(i-100) * time.Second), ActorID: "opaque-key-id", Action: "mcp.publish"}
		if err := s.BeginAudit(ctx, pending); err != nil {
			t.Fatal(err)
		}
		if i == 100 {
			pending.Outcome = "failure"
			if err := s.FinishAudit(ctx, pending); err != nil {
				t.Fatal(err)
			}
		}
	}
	events := history(365, 100)
	if events[0].Outcome != "failure" || !events[0].Time.Equal(now) || !events[99].Time.Equal(now.Add(-99*time.Second)) {
		t.Fatal("history is not bounded newest first")
	}
}
