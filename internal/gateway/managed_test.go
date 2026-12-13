package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

type managedCatalog struct {
	datasetTestCatalog
	meta  control.Connection
	uri   string
	err   error
	reads atomic.Int64
}

func (c *managedCatalog) URI(context.Context, control.Connection) (string, error) {
	c.reads.Add(1)
	return c.uri, c.err
}

func (c *managedCatalog) GetConnection(_ context.Context, id string) (control.Connection, error) {
	if id != c.meta.ID {
		return control.Connection{}, control.ErrNotFound
	}
	return c.meta, nil
}

func managedServer(t *testing.T) (*Server, *managedCatalog) {
	t.Helper()
	store := &managedCatalog{
		meta: control.Connection{ID: "sales", Generation: "gen1", Revision: "rev1", Databases: map[string][]string{"sales": {"orders", "items"}}},
		uri:  "mongodb://127.0.0.1:1/?directConnection=true&serverSelectionTimeoutMS=20",
	}
	s := &Server{admin: &administration{store: store}}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s, store
}

func checkout(t *testing.T, s *Server, meta control.Connection) (*mongo.Client, func()) {
	t.Helper()
	c, release, err := s.openRecord(t.Context(), meta, meta.Databases)
	if err != nil {
		t.Fatal(err)
	}
	return c.client, release
}

func TestManagedReuseKeepsGrantsRequestLocal(t *testing.T) {
	s, store := managedServer(t)
	const readers = 16
	clients := make(chan *mongo.Client, readers)
	var wg sync.WaitGroup
	for i := range readers {
		wg.Go(func() {
			collection := store.meta.Databases["sales"][i%2]
			token := &control.Token{Grants: []control.Grant{{ConnectionID: "sales", Generation: "gen1", Database: "sales", Collection: collection}}}
			ctx := context.WithValue(t.Context(), tokenContextKey{}, token)
			r := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
			c, release, err := s.resolve(r, "sales", "sales", collection, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			if !slices.Equal(c.databases["sales"], []string{collection}) {
				t.Error("another reader's grants were reused")
			}
			clients <- c.client
		})
	}
	wg.Wait()
	close(clients)
	warm, release := checkout(t, s, store.meta)
	defer release()
	for c := range clients {
		if c != warm {
			t.Fatal("parallel and subsequent requests did not reuse one client")
		}
	}
	if store.reads.Load() != readers+1 {
		t.Fatal("expected exactly one credential check per request")
	}
}

func TestManagedRotationAndShutdownDrainReaders(t *testing.T) {
	s, store := managedServer(t)
	first, release := checkout(t, s, store.meta)
	other, done := checkout(t, s, store.meta)
	if first != other {
		t.Error("active client was not shared")
	}
	store.meta.Revision = "rev2"
	next, finish := checkout(t, s, store.meta)
	if first == next {
		t.Fatal("reused a client after revision change")
	}
	release()
	if errors.Is(other.Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("disconnected a client while still in use")
	}
	done()
	if !errors.Is(other.Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("retired client still connected after last release")
	}
	if err := s.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if errors.Is(next.Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("shutdown interrupted a live reader")
	}
	finish()
	if !errors.Is(next.Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("shutdown did not drain last reader")
	}
	if _, release, err := s.openRecord(t.Context(), store.meta, nil); err == nil {
		release()
		t.Fatal("acquired new client after shutdown")
	}
}

func TestManagedWarmClientRechecksCredentials(t *testing.T) {
	s, store := managedServer(t)
	client, release := checkout(t, s, store.meta)
	release()
	for _, change := range []func(){
		func() { store.meta.ID = "other" },
		func() { store.meta.Generation = "gen2" },
		func() { store.uri += "&timeoutMS=25" },
	} {
		change()
		next, done := checkout(t, s, store.meta)
		done()
		if client == next {
			t.Fatal("reused client for a different source or credential")
		}
		client = next
	}
	store.err = control.ErrUnauthorized
	if _, _, err := s.openRecord(t.Context(), store.meta, nil); !errors.Is(err, control.ErrUnauthorized) {
		t.Fatalf("disabled credential returned %v", err)
	}
	if !errors.Is(client.Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("disabled credential left an idle client")
	}
}

func TestManagedOpeningFailureDoesNotPoisonRetries(t *testing.T) {
	s, store := managedServer(t)
	// Hold the initial lease to simulate a blocked SRV lookup.
	e, _, _ := s.managed.reserve(store.meta, sha256.Sum256([]byte(store.uri)))
	defer s.managed.release(e)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.openRecord(ctx, store.meta, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting reader did not cancel: %v", err)
	}
	e.err = errors.New("temporary lookup failure")
	close(e.ready)
	if _, _, err := s.openRecord(t.Context(), store.meta, nil); !errors.Is(err, e.err) {
		t.Fatalf("wrong initialization error: %v", err)
	}
	// Retry while the first caller is still returning the failure.
	_, release := checkout(t, s, store.meta)
	release()
}

func TestManagedCacheHitRequiresLiveCredential(t *testing.T) {
	s, store := managedServer(t)
	store.dataset = control.Dataset{ID: "revenue", ConnectionID: store.meta.ID, Database: "sales", Collection: "orders",
		SourceGeneration: store.meta.Generation, Revision: "v1", Fields: []engine.Field{{Name: "_id", Type: "TEXT"}}}
	// Prime the driver with one query response. A hit must recheck the secret
	// without running the query again, and a different secret must miss.
	prime := func(value string) {
		t.Helper()
		opts := options.Client()
		opts.Deployment = drivertest.NewMockDeployment(bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{
			"id": int64(0), "ns": "sales.orders", "firstBatch": bson.A{bson.M{"c0": value}},
		}}})
		e, fresh, retired := s.managed.reserve(store.meta, sha256.Sum256([]byte(store.uri)))
		retired.disconnect()
		if !fresh {
			t.Fatal("expected a fresh client")
		}
		e.conn.client, e.err = mongo.Connect(opts)
		close(e.ready)
		s.managed.release(e)
	}
	query := func(status int, cache string) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/v1/query", nil)
		before := store.reads.Load()
		s.datasetReport(w, r, reportRequest{database: control.DatasetDatabase, collection: "revenue", fields: []string{"_id"}})
		if w.Code != status || w.Header().Get("X-MLC-Cache") != cache || store.reads.Load() != before+1 {
			t.Fatalf("status %d cache %q credential reads %d", w.Code, w.Header().Get("X-MLC-Cache"), store.reads.Load()-before)
		}
		return w.Body.String()
	}
	prime("first")
	first := query(200, "MISS")
	if first != query(200, "HIT") {
		t.Fatal("cached result changed")
	}
	store.err = control.ErrUnauthorized
	query(401, "")
	store.err = nil
	store.uri += "&timeoutMS=25"
	prime("second")
	if first == query(200, "MISS") {
		t.Fatal("replayed rows from the previous credential")
	}
}

func TestManagedIdleExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p managedClients
		meta := control.Connection{ID: "sales"}
		first, _, _ := p.reserve(meta, [32]byte{})
		since := time.Now()
		p.release(first)
		time.Sleep(managedIdleTime / 2)
		again, _, _ := p.reserve(meta, [32]byte{})
		if first != again {
			t.Fatal("lost warm client")
		}
		time.Sleep(managedIdleTime)
		p.release(again)
		p.expire(first, since)
		p.mu.Lock()
		current := p.entries[meta.ID]
		p.mu.Unlock()
		if current != first {
			t.Fatal("old timer removed a newer lease")
		}
		time.Sleep(managedIdleTime)
		synctest.Wait()
		if len(p.entries) != 0 {
			t.Fatal("idle client remained cached")
		}
	})
}

func TestManagedCapacityEvictsOnlyIdle(t *testing.T) {
	s, store := managedServer(t)
	var releases []func()
	var clients []*mongo.Client
	for i := range maxManagedClients + 1 {
		store.meta.ID = strconv.Itoa(i)
		c, done := checkout(t, s, store.meta)
		releases = append(releases, done)
		clients = append(clients, c)
		t.Cleanup(done)
	}
	releases[maxManagedClients]()
	if !errors.Is(clients[maxManagedClients].Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("overflow client remained connected")
	}
	releases[1]()
	releases[2]()
	_, done := checkout(t, s, store.meta)
	done()
	if !errors.Is(clients[1].Ping(t.Context(), nil), mongo.ErrClientDisconnected) {
		t.Fatal("least recently used idle client was not evicted")
	}
	for _, i := range []int{0, 2} {
		store.meta.ID = strconv.Itoa(i)
		c, done := checkout(t, s, store.meta)
		done()
		if clients[i] != c {
			t.Fatalf("evicted client %d", i)
		}
	}
}
