package control

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.mongodb.org/mongo-driver/v2/mongo/writeconcern"
)

// MongoMaintenance is for an offline standalone installation. Stop all serving
// processes and hold the installation lock before making changes.
type MongoMaintenance struct {
	URI, Database, OwnerEmail string
	Key                       []byte
}

type offlineCatalog struct {
	*MongoStore
	owner Account
	pin   []byte
}

// Read the existing owner and key pin without bootstrapping a new database.
// Each operation must authenticate the pin before it can modify the catalog.
func (m MongoMaintenance) open(ctx context.Context) (*offlineCatalog, error) {
	id, err := AccountID(m.OwnerEmail)
	if err != nil {
		return nil, ErrInvalid
	}
	// The host can replace its key file once the database acknowledges the
	// final pin. Require durable writes before that handoff.
	opts := options.Database().SetReadPreference(readpref.Primary()).SetWriteConcern(writeconcern.Journaled())
	s, err := connectMongo(m.URI, m.Database, m.Key, opts)
	if err != nil {
		return nil, err
	}
	var row struct{ Check []byte }
	if err := s.db.Collection("settings").FindOne(ctx, bson.M{"_id": keyPinID}).Decode(&row); err != nil {
		s.Close()
		return nil, errors.New("cannot read the existing catalog key pin")
	}
	owner, err := s.Account(ctx, id)
	if err != nil || !owner.Primary || owner.Disabled || owner.Role != RoleOwner || owner.Revision == "" ||
		owner.Email != strings.ToLower(strings.TrimSpace(m.OwnerEmail)) {
		s.Close()
		return nil, errors.New("cannot verify the installation owner")
	}
	return &offlineCatalog{s, owner, row.Check}, nil
}

func (c *offlineCatalog) verify(ctx context.Context, key cipher.AEAD) error {
	if _, err := key.Open(nil, nil, c.pin, c.keyContext()); err != nil {
		return errCredential
	}
	return c.credentials(ctx, key, nil)
}

// Check verifies the catalog and decrypts every connection locally. It never
// contacts the reporting databases or changes any catalog records.
func (m MongoMaintenance) Check(ctx context.Context) error {
	c, err := m.open(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.verify(ctx, c.cipher)
}

func (m MongoMaintenance) RecoverOwner(ctx context.Context, password string) error {
	return m.reset(ctx, password, false)
}

func (m MongoMaintenance) SanitizeRestore(ctx context.Context, password string) error {
	return m.reset(ctx, password, true)
}

func (m MongoMaintenance) reset(ctx context.Context, password string, restore bool) error {
	c, err := m.open(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	previous := c.owner.Revision
	if err := c.owner.SetPassword(password, true); err != nil {
		return err
	}
	if !restore {
		if err := c.verify(ctx, c.cipher); err != nil {
			return err
		}
		// Changing the revision also invalidates every prior owner session.
		return c.UpdateAccount(ctx, c.owner, previous)
	}
	if err := c.begin(ctx, "restore", c.cipher); err != nil {
		return err
	}
	// A snapshot predates subsequent revocations. Discard all delegated access
	// while preserving definitions and grant records for manual review.
	if err := c.SetMCPEnabled(ctx, false); err != nil {
		return err
	}
	for _, name := range []string{"sessions", "queryDrafts"} {
		if _, err := c.db.Collection(name).DeleteMany(ctx, bson.M{}); err != nil {
			return err
		}
	}
	for _, name := range []string{"tokens", mcpTokens} {
		if _, err := c.db.Collection(name).UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"revoked": true}}); err != nil {
			return err
		}
	}
	// Re-enabling a reviewed account must not revive its pre-snapshot password.
	if _, err := c.db.Collection("accounts").UpdateMany(ctx, bson.M{"_id": bson.M{"$ne": c.owner.ID}}, bson.M{
		"$set":   bson.M{"disabled": true, "mustChangePassword": true, "revision": rand.Text()},
		"$unset": bson.M{"passwordHash": ""},
	}); err != nil {
		return err
	}
	if err := c.UpdateAccount(ctx, c.owner, previous); err != nil {
		return err
	}
	return c.finish(ctx, c.cipher)
}

// A standalone mongod has no multi-document transactions. Seal the next key's
// proof under the current key and an operation-specific context. Both old and
// new gateway binaries reject this temporary pin at startup. A retry requires
// the same operation and the same key files, even if no row has been changed.
func (c *offlineCatalog) begin(ctx context.Context, operation string, next cipher.AEAD) error {
	aad := append(c.keyContext(), "/"+operation...)
	if proof, err := c.cipher.Open(nil, nil, c.pin, aad); err == nil {
		if _, err := next.Open(nil, nil, proof, c.keyContext()); err != nil {
			return errCredential
		}
		return nil
	}
	if err := c.verify(ctx, c.cipher); err != nil {
		return err
	}
	proof := next.Seal(nil, nil, nil, c.keyContext())
	return c.replacePin(ctx, c.cipher.Seal(nil, nil, proof, aad))
}

func (c *offlineCatalog) finish(ctx context.Context, key cipher.AEAD) error {
	if err := c.credentials(ctx, key, nil); err != nil {
		return err
	}
	return c.replacePin(ctx, key.Seal(nil, nil, nil, c.keyContext()))
}

func (c *offlineCatalog) replacePin(ctx context.Context, replacement []byte) error {
	result, err := c.db.Collection("settings").UpdateOne(ctx,
		bson.M{"_id": keyPinID, "check": c.pin}, bson.M{"$set": bson.M{"check": replacement}})
	if err != nil {
		return err
	}
	if result.MatchedCount != 1 {
		return ErrConflict
	}
	c.pin = replacement
	return nil
}

// RotateKey leaves connection generations, dataset revisions and grants intact.
// Replace the installation key file only after this call succeeds.
func (m MongoMaintenance) RotateKey(ctx context.Context, nextKey []byte) error {
	next, err := catalogCipher(nextKey)
	if err != nil || bytes.Equal(m.Key, nextKey) {
		return ErrInvalid
	}
	c, err := m.open(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := next.Open(nil, nil, c.pin, c.keyContext()); err == nil {
		// Retrying between committing the catalog and renaming the host file.
		return c.verify(ctx, next)
	}
	if err := c.begin(ctx, "rotate", next); err != nil {
		return err
	}
	if err := c.credentials(ctx, c.cipher, next); err != nil {
		return err
	}
	return c.finish(ctx, next)
}

// A nil replacement selects read-only validation. Each write compares the
// original ciphertext to avoid overwriting a concurrent credential change.
func (c *offlineCatalog) credentials(ctx context.Context, current, replacement cipher.AEAD) error {
	collection := c.db.Collection("connections")
	cursor, err := collection.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"generation": 1, "credential": 1}))
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var row struct {
			ID         string `bson:"_id"`
			Generation string
			Credential []byte
		}
		if err := cursor.Decode(&row); err != nil {
			return err
		}
		aad := []byte(row.ID + "/" + row.Generation)
		if replacement != nil {
			if _, err := replacement.Open(nil, nil, row.Credential, aad); err == nil {
				continue // Already rotated before an interruption.
			}
		}
		data, err := current.Open(nil, nil, row.Credential, aad)
		if err != nil {
			return errCredential
		}
		if replacement != nil {
			sealed := replacement.Seal(nil, nil, data, aad)
			result, err := collection.UpdateOne(ctx,
				bson.M{"_id": row.ID, "generation": row.Generation, "credential": row.Credential},
				bson.M{"$set": bson.M{"credential": sealed}})
			if err != nil {
				return err
			}
			if result.MatchedCount != 1 {
				return ErrConflict
			}
		}
	}
	return cursor.Err()
}
