package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/engine"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func testCatalog(t *testing.T) (MongoMaintenance, *MongoStore, Account) {
	t.Helper()
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable MongoDB server")
	}
	m := MongoMaintenance{URI: uri, Database: "mlc_test_" + rand.Text(), Key: make([]byte, 32), OwnerEmail: "owner@example.test"}
	rand.Read(m.Key)
	ctx := t.Context()
	if err := m.Check(ctx); err == nil {
		t.Fatal("empty catalog accepted")
	}
	s, err := connectMongo(uri, m.Database, m.Key)
	if err != nil {
		t.Fatal(err)
	}
	names, err := s.db.ListCollectionNames(ctx, bson.M{})
	s.Close()
	if err != nil || len(names) != 0 {
		t.Fatal("preflight created collections", names, err)
	}
	s, err = OpenMongo(ctx, uri, m.Database, m.Key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.db.Drop(context.Background())
		s.Close()
	})
	owner, _, err := NewAccount(m.OwnerEmail, RoleOwner, true)
	if err != nil || s.BootstrapAccount(ctx, owner) != nil {
		t.Fatal("unable to initialize the test owner")
	}
	return m, s, owner
}

func TestRecoverPrimaryOwner(t *testing.T) {
	m, s, owner := testCatalog(t)
	ctx := t.Context()
	member, _, err := NewAccount("editor@example.test", RoleEditor, false)
	if err != nil || s.CreateAccount(ctx, member) != nil {
		t.Fatal("create member")
	}
	session, _, err := s.MintAccountSession(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.MintAccountSession(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	wrong := m
	wrong.OwnerEmail = member.Email
	if wrong.Check(ctx) == nil || wrong.RecoverOwner(ctx, password) == nil {
		t.Fatal("non-primary account accepted")
	}
	wrong = m
	wrong.Key = make([]byte, 32)
	if wrong.Check(ctx) == nil || wrong.RecoverOwner(ctx, password) == nil || m.RecoverOwner(ctx, "short") == nil || s.CheckSession(ctx, session) != nil {
		t.Fatal("invalid recovery accepted or changed an account")
	}
	if err = m.RecoverOwner(ctx, password); err != nil {
		t.Fatal(err)
	}
	reset, err := s.Account(ctx, owner.ID)
	if err != nil || !reset.PasswordMatches(password) || !reset.MustChangePassword || !reset.Primary || reset.Revision == owner.Revision {
		t.Fatal("primary reset did not require credential change")
	}
	if !errors.Is(s.CheckSession(ctx, session), ErrUnauthorized) || s.CheckSession(ctx, other) != nil {
		t.Fatal("recovery must revoke only the primary owner's sessions")
	}
}

func TestSanitizeRestoredMongo(t *testing.T) {
	m, s, owner := testCatalog(t)
	ctx := t.Context()
	member, oldPassword, err := NewAccount("other@example.test", RoleOwner, false)
	if err != nil || s.CreateAccount(ctx, member) != nil {
		t.Fatal("create member")
	}
	session, _, err := s.MintAccountSession(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.MintTicket(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	grant := Grant{ConnectionID: "sales", Database: "orders", Collection: "november", Generation: "one"}
	report, key, err := s.Issue(ctx, "synthetic", []Grant{grant})
	if err != nil || s.SetMCPEnabled(ctx, true) != nil {
		t.Fatal("issue key")
	}
	_, agentKey, err := s.IssueMCPToken(ctx, "agent", []Grant{grant}, time.Now().Add(time.Hour), true, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Collection("queryDrafts").InsertOne(ctx, bson.M{"_id": "stale"}); err != nil {
		t.Fatal(err)
	}
	if m.SanitizeRestore(ctx, "short") == nil || s.CheckSession(ctx, session) != nil {
		t.Fatal("invalid restore credentials caused a mutation")
	}
	// A restore interrupted halfway through must refuse ordinary startup and
	// recovery until the remaining access records are reconciled.
	admin, err := m.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if err := admin.begin(ctx, "restore", admin.cipher); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetMCPEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if m.Check(ctx) == nil || m.RecoverOwner(ctx, rand.Text()) == nil {
		t.Fatal("unfinished restore accepted")
	}
	password := rand.Text()
	if err := m.SanitizeRestore(ctx, password); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	reset, err := s.Account(ctx, owner.ID)
	if err != nil || !reset.PasswordMatches(password) || !reset.MustChangePassword {
		t.Fatal("primary owner not reset")
	}
	disabled, err := s.Account(ctx, member.ID)
	if err != nil || !disabled.Disabled || disabled.TemporaryPasswordExpiresAt != nil || disabled.PasswordMatches(oldPassword) {
		t.Fatal("restored account could be revived with stale credentials")
	}
	if _, _, err = s.ExchangeTicket(ctx, ticket); !errors.Is(err, ErrUnauthorized) || !errors.Is(s.CheckSession(ctx, session), ErrUnauthorized) {
		t.Fatal("restored session or ticket remained valid")
	}
	if _, err := s.Authenticate(ctx, key); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("reporting key revived")
	}
	tokens, err := s.Tokens(ctx)
	if err != nil || len(tokens) != 1 || !tokens[0].Revoked || !reflect.DeepEqual(tokens[0].Grants, report.Grants) {
		t.Fatal("missing reporting grant record")
	}
	if enabled, err := s.MCPEnabled(ctx); err != nil || enabled || s.SetMCPEnabled(ctx, true) != nil {
		t.Fatal("MCP still enabled")
	}
	if _, err := s.AuthenticateMCP(ctx, agentKey); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("old agent key revived")
	}
	if n, err := s.db.Collection("queryDrafts").CountDocuments(ctx, bson.M{}); err != nil || n != 0 {
		t.Fatal("a restored agent draft remained actionable")
	}
}

func TestRotateCatalogKey(t *testing.T) {
	m, s, _ := testCatalog(t)
	ctx := t.Context()
	const source = "mongodb://readonly:fixture@source.example/analytics"
	names := map[string][]string{"analytics": {"orders"}}
	c, err := s.SaveConnection(ctx, "source", names, source, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveConnection(ctx, "second", names, source, ""); err != nil {
		t.Fatal(err)
	}
	d, err := s.SaveDataset(ctx, Dataset{ID: "revenue", ConnectionID: c.ID, Database: "analytics", Collection: "orders", SourceGeneration: c.Generation, Pipeline: []byte("[]"), Fields: []engine.Field{{Name: "amount", Type: "NUMBER"}}})
	if err != nil {
		t.Fatal(err)
	}
	token, bearer, err := s.Issue(ctx, "read", []Grant{{ConnectionID: DatasetConnection, Database: DatasetDatabase, Collection: d.ID, Generation: d.Revision, Fields: []string{"amount"}}})
	if err != nil {
		t.Fatal(err)
	}
	next := m
	next.Key = make([]byte, 32)
	rand.Read(next.Key)
	if err := m.Check(ctx); err != nil || next.Check(ctx) == nil || m.RotateKey(ctx, make([]byte, 16)) == nil || m.RotateKey(ctx, m.Key) == nil {
		t.Fatal("key validation failed")
	}
	// Simulate an interrupted rotation after the guard and one credential.
	admin, err := m.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	target, err := catalogCipher(next.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.begin(ctx, "rotate", target); err != nil {
		t.Fatal(err)
	}
	sealed := target.Seal(nil, nil, []byte(source), []byte(c.ID+"/"+c.Generation))
	if _, err := s.db.Collection("connections").UpdateOne(ctx, bson.M{"_id": c.ID}, bson.M{"$set": bson.M{"credential": sealed}}); err != nil {
		t.Fatal(err)
	}
	for _, k := range [][]byte{m.Key, next.Key} {
		if accepted, err := OpenMongo(ctx, m.URI, m.Database, k); err == nil {
			accepted.Close()
			t.Fatal("mixed catalog permitted normal startup")
		}
	}
	if m.RotateKey(ctx, make([]byte, 32)) == nil || m.Check(ctx) == nil || m.SanitizeRestore(ctx, rand.Text()) == nil {
		t.Fatal("mismatched recovery accepted")
	}
	if err := m.RotateKey(ctx, next.Key); err != nil {
		t.Fatal(err)
	}
	if err := m.RotateKey(ctx, next.Key); err != nil {
		t.Fatal("retry after database commit", err)
	}
	if m.Check(ctx) == nil || next.Check(ctx) != nil {
		t.Fatal("wrong encryption key accepted")
	}
	reopened, err := OpenMongo(ctx, m.URI, m.Database, next.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if after, err := reopened.GetConnection(ctx, c.ID); err != nil || !reflect.DeepEqual(after, c) {
		t.Fatal("rotation changed connection revision or generation")
	}
	if after, err := reopened.GetDataset(ctx, d.ID); err != nil || !reflect.DeepEqual(after, d) {
		t.Fatal("rotation changed dataset")
	}
	if after, err := reopened.Authenticate(ctx, bearer); err != nil || !reflect.DeepEqual(after, token) {
		t.Fatal("rotation changed reporting grant")
	}
	if read, err := reopened.URI(ctx, c); err != nil || read != source {
		t.Fatal("rotated credential unreadable")
	}
	raw, err := s.db.Collection("connections").FindOne(ctx, bson.M{"_id": c.ID}).Raw()
	if err != nil || bytes.Contains(raw, []byte(source)) {
		t.Fatal("unsealed URI")
	}
	if _, err := s.db.Collection("connections").UpdateOne(ctx, bson.M{"_id": c.ID}, bson.M{"$set": bson.M{"credential": []byte("bad")}}); err != nil {
		t.Fatal(err)
	}
	if next.Check(ctx) == nil || next.RotateKey(ctx, m.Key) == nil {
		t.Fatal("corrupt source credential passed preflight")
	}
}
