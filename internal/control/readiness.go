package control

import (
	"context"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/api/iterator"
)

// Ready checks the configured Firestore database without reading settings values.
// An empty catalog is usable, a missing database is not.
func (s *Store) Ready(ctx context.Context) error {
	docs := s.db.Collection("settings").Select().Limit(1).Documents(ctx)
	defer docs.Stop()
	_, err := docs.Next()
	if err == iterator.Done {
		return nil
	}
	return err
}

// CheckStartup also exercises the policy read and write access needed by
// BeginAudit. Create and delete a fresh document in one atomic commit, so even
// an ambiguous commit result can be retried without leaving state or history.
func (s *Store) CheckStartup(ctx context.Context) error {
	if err := s.Ready(ctx); err != nil {
		return err
	}
	if _, err := s.auditDays(ctx); err != nil {
		return err
	}
	probe := s.db.Collection("startupProbes").NewDoc()
	return s.db.RunTransaction(ctx, func(_ context.Context, tx *firestore.Transaction) error {
		if err := tx.Create(probe, map[string]bool{"ok": true}); err != nil {
			return err
		}
		return tx.Delete(probe)
	})
}

// Ready checks the existing installation key without upserting a missing pin.
// A mismatched key after a restore must fail this check even on a healthy server.
func (s *MongoStore) Ready(ctx context.Context) error {
	var row struct{ Check []byte }
	if err := s.db.Collection("settings").FindOne(ctx, bson.M{"_id": keyPinID}).Decode(&row); err != nil {
		return err
	}
	_, err := s.cipher.Open(nil, nil, row.Check, s.keyContext())
	return err
}
