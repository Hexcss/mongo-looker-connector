package control

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFirestoreReadinessIncludesEmptyCatalogAndChecksConnectivity(t *testing.T) {
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to test readiness")
	}
	ctx := t.Context()
	db, err := firestore.NewClientWithDatabase(ctx, "mlc-test", fmt.Sprintf("ready-%x", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: db}
	if err = store.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Collection("settings").Doc("ready").Set(ctx, map[string]bool{"exists": true}); err != nil {
		t.Fatal(err)
	}
	if err = store.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if store.Ready(canceled) == nil {
		t.Fatal("canceled readiness passed")
	}
}

func TestMongoReadinessVerifiesKeyWithoutInitializingCatalog(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable database")
	}
	ctx := t.Context()
	s, err := OpenMongo(ctx, uri, "mlc_test_"+rand.Text(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer s.db.Drop(ctx)
	if err = s.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	key := bson.M{"_id": keyPinID}
	settings := s.db.Collection("settings")
	if _, err = settings.UpdateOne(ctx, key, bson.M{"$set": bson.M{"check": []byte("bad")}}); err != nil {
		t.Fatal(err)
	}
	if s.Ready(ctx) == nil {
		t.Fatal("corrupt pin accepted")
	}
	if _, err = settings.DeleteOne(ctx, key); err != nil {
		t.Fatal(err)
	}
	if s.Ready(ctx) == nil {
		t.Fatal("missing pin accepted")
	}
	if n, err := settings.CountDocuments(ctx, key); err != nil || n != 0 {
		t.Fatal("probe created a missing key pin", err)
	}
}
