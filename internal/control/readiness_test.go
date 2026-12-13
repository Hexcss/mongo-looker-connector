package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func TestFirestoreStartupRequiresWorkingAuditReadsAndWrites(t *testing.T) {
	addr := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if addr == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to test startup")
	}
	// Reproduce a new deployment where reads already work but writes still fail.
	var denyWrites atomic.Bool
	denyWrites.Store(true)
	conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			if strings.HasSuffix(method, "/Commit") && denyWrites.Load() {
				return status.Error(codes.PermissionDenied, "write denied")
			}
			return invoke(ctx, method, req, reply, cc, opts...)
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := t.Context()
	db, err := firestore.NewClientWithDatabase(ctx, "mlc-test", fmt.Sprintf("startup-%x", time.Now().UnixNano()), option.WithGRPCConn(conn))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: db}
	if err = store.Ready(ctx); err != nil {
		t.Fatal("runtime readiness must stay read-only", err)
	}
	if err = store.CheckStartup(ctx); status.Code(err) != codes.PermissionDenied {
		t.Fatal("startup accepted a read-only catalog", err)
	}
	denyWrites.Store(false)
	for range 2 {
		if err = store.CheckStartup(ctx); err != nil {
			t.Fatal("usable empty catalog rejected", err)
		}
	}
	for _, name := range []string{"startupProbes", auditCollection, "settings"} {
		docs, err := db.Collection(name).Documents(ctx).GetAll()
		if err != nil || len(docs) != 0 {
			t.Fatalf("unexpected startup side effects in %s: %d documents, %v", name, len(docs), err)
		}
	}
	if _, err = db.Collection("settings").Doc(auditPolicy).Set(ctx, auditSettings{}); err != nil {
		t.Fatal(err)
	}
	if err = store.CheckStartup(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatal("startup accepted invalid audit retention", err)
	}
}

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
