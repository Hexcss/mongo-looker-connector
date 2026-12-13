package control

import (
	"context"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (s *Store) SetReportingTokenExpiry(ctx context.Context, id string, expiry time.Time) error {
	return s.setTokenExpiry(ctx, "tokens", id, expiry)
}

func (s *MongoStore) SetReportingTokenExpiry(ctx context.Context, id string, expiry time.Time) error {
	return s.setTokenExpiry(ctx, "tokens", id, expiry)
}

// Keep one timestamp precision for both stores. An expiration is exclusive.
func tokenExpiry(t time.Time) (time.Time, error) {
	t = t.UTC().Truncate(time.Millisecond)
	if t.Year() > 9999 || !time.Now().Before(t) {
		return time.Time{}, ErrInvalid
	}
	return t, nil
}

func (s *Store) setTokenExpiry(ctx context.Context, collection, id string, expiry time.Time) error {
	end, err := tokenExpiry(expiry)
	if err != nil || !tokenID.MatchString(id) {
		return ErrInvalid
	}
	ref := s.db.Collection(collection).Doc(id)
	err = s.db.RunTransaction(ctx, func(_ context.Context, tx *firestore.Transaction) error {
		doc, err := tx.Get(ref)
		if err != nil {
			return err
		}
		var current Token
		if err = doc.DataTo(&current); err != nil {
			return err
		}
		if !current.Active(time.Now()) || (collection == mcpTokens && current.ExpiresAt == nil) {
			return ErrConflict
		}
		return tx.Update(ref, []firestore.Update{{Path: "expiresAt", Value: end}})
	})
	return storedError(err)
}

func (s *MongoStore) setTokenExpiry(ctx context.Context, collection, id string, expiry time.Time) error {
	end, err := tokenExpiry(expiry)
	if err != nil || !tokenID.MatchString(id) {
		return ErrInvalid
	}
	c := s.db.Collection(collection)
	filter := bson.M{"_id": id, "revoked": false}
	active := bson.M{"$gt": time.Now()}
	if collection == mcpTokens {
		filter["expiresAt"] = active
	} else {
		// A null equality also matches legacy documents without an expiry.
		filter["$or"] = bson.A{bson.M{"expiresAt": nil}, bson.M{"expiresAt": active}}
	}
	result, err := c.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"expiresAt": end}})
	if err != nil {
		return mongoError(err)
	}
	if result.MatchedCount == 0 {
		return revisionResult(ctx, c, id, mongo.ErrNoDocuments)
	}
	return nil
}
