package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDraftSlotLimits(t *testing.T) {
	rows := []QueryDraft{{ID: "legacy"}}
	for i := 0; i < draftKeyLimit; i++ {
		draft := QueryDraft{ID: fmt.Sprint(i), CreatorID: "key"}
		if err := assignDraftSlots(rows, &draft); err != nil {
			t.Fatal(err)
		}
		if draft.WorkspaceSlot != i+1 || draft.CreatorSlot != i {
			t.Fatal("quota did not reserve the legacy row", draft)
		}
		rows = append(rows, draft)
	}
	if err := assignDraftSlots(rows, &QueryDraft{CreatorID: "key"}); !errors.Is(err, ErrDraftQuota) {
		t.Fatalf("full key: %v", err)
	}
	if err := assignDraftSlots(rows, &QueryDraft{CreatorID: "another"}); err != nil {
		t.Fatal("other key was throttled", err)
	}
	for len(rows) < draftListLimit {
		draft := QueryDraft{ID: fmt.Sprint(len(rows)), CreatorID: fmt.Sprint(len(rows))}
		if err := assignDraftSlots(rows, &draft); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, draft)
	}
	if err := assignDraftSlots(rows, &QueryDraft{CreatorID: "new"}); !errors.Is(err, ErrDraftQuota) {
		t.Fatalf("full workspace: %v", err)
	}
}

type draftCatalog interface {
	SaveQueryDraft(context.Context, QueryDraft) error
	GetQueryDraft(context.Context, string) (QueryDraft, error)
	DeleteQueryDraft(context.Context, string) error
	QueryDrafts(context.Context) ([]QueryDraft, error)
}

func TestDraftMongo(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable database")
	}
	ctx := t.Context()
	s, err := OpenMongo(ctx, uri, "draft_"+rand.Text(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer s.db.Drop(ctx)
	c := s.db.Collection("queryDrafts")
	exerciseDraftLimits(t, s, func(id string) error {
		_, err := c.InsertOne(ctx, bson.M{"_id": id, "createdAt": time.Now()})
		return err
	}, func(id string) error {
		_, err := c.UpdateByID(ctx, id, bson.M{"$set": bson.M{"expiresAt": time.Now().Add(-time.Hour)}})
		return err
	})
}

func TestDraftFirestore(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to a disposable emulator")
	}
	ctx := t.Context()
	db, err := firestore.NewClientWithDatabase(ctx, "mlc-test", fmt.Sprintf("draft-%x", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Store{db: db}
	c := db.Collection("queryDrafts")
	exerciseDraftLimits(t, s, func(id string) error {
		_, err := c.Doc(id).Create(ctx, map[string]any{"id": id, "createdAt": time.Now()})
		return err
	}, func(id string) error {
		_, err := c.Doc(id).Update(ctx, []firestore.Update{{Path: "expiresAt", Value: time.Now().Add(-time.Hour)}})
		return err
	})
}

func exerciseDraftLimits(t *testing.T, s draftCatalog, legacy, expire func(string) error) {
	t.Helper()
	ctx := t.Context()
	save := func(id, author string) error {
		return s.SaveQueryDraft(ctx, QueryDraft{ID: id, CreatorID: author, PipelineText: "[]"})
	}
	// Old records have neither a creator nor an expiration. They remain readable
	// and reserve workspace capacity, but never consume a particular key's quota.
	for i := 0; i < draftListLimit-draftKeyLimit-1; i++ {
		if err := legacy(fmt.Sprintf("legacy-%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if row, err := s.GetQueryDraft(ctx, "legacy-00"); err != nil || row.CreatorID != "" || row.ExpiresAt != nil {
		t.Fatalf("legacy read: %+v %v", row, err)
	}
	for i := 0; i < draftKeyLimit-1; i++ {
		if err := save(fmt.Sprint(i), "first"); err != nil {
			t.Fatal(err)
		}
	}
	atBoundary := func(authors [2]string) {
		t.Helper()
		errs := make(chan error, 2)
		start := make(chan struct{})
		for i, author := range authors {
			go func() {
				<-start
				errs <- save(fmt.Sprintf("%s-%d", author, i), author)
			}()
		}
		close(start)
		a, b := <-errs, <-errs
		if !(a == nil && errors.Is(b, ErrDraftQuota) || b == nil && errors.Is(a, ErrDraftQuota)) {
			t.Fatalf("concurrent saves at quota: %v / %v", a, b)
		}
	}
	atBoundary([2]string{"first", "first"})
	atBoundary([2]string{"second", "third"})
	first, err := s.GetQueryDraft(ctx, "0")
	if err != nil || first.CreatorID != "first" || first.ExpiresAt == nil || first.ExpiresAt.Sub(first.CreatedAt) != draftRetention {
		t.Fatalf("creator/retention: %+v %v", first, err)
	}
	if err := save("0", "first"); err != nil {
		t.Fatal("retry at quota", err)
	}
	retry, err := s.GetQueryDraft(ctx, "0")
	if err != nil || !retry.CreatedAt.Equal(first.CreatedAt) || retry.ExpiresAt == nil || !retry.ExpiresAt.Equal(*first.ExpiresAt) {
		t.Fatal("retry changed creation time or expiry", err)
	}
	if err := expire("0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetQueryDraft(ctx, "0"); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired detail", err)
	}
	rows, err := s.QueryDrafts(ctx)
	if err != nil || len(rows) != draftListLimit-1 {
		t.Fatal("active list", len(rows), err)
	}
	for _, row := range rows {
		if row.ID == "0" || row.PipelineText != "" {
			t.Fatal("expired draft or pipeline in metadata list")
		}
	}
	if err := save("replacement", "first"); err != nil {
		t.Fatal("expiry did not release quotas", err)
	}
	if err := s.DeleteQueryDraft(ctx, "legacy-00"); err != nil {
		t.Fatal(err)
	}
	if err := save("last", "fourth"); err != nil {
		t.Fatal("discard did not release quota", err)
	}
}
