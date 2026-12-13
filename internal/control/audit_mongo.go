package control

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (s *MongoStore) auditDays(ctx context.Context) (int, error) {
	var row auditSettings
	err := s.db.Collection("settings").FindOne(ctx, bson.M{"_id": auditPolicy}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return defaultAuditDays, nil
	}
	if err != nil {
		return 0, err
	}
	return auditDays(row.Days)
}

func (s *MongoStore) SetAuditRetention(ctx context.Context, days int) error {
	if _, err := auditDays(days); err != nil {
		return err
	}
	_, err := s.db.Collection("settings").UpdateOne(ctx, bson.M{"_id": auditPolicy}, bson.M{"$set": auditSettings{Days: days}}, options.UpdateOne().SetUpsert(true))
	return mongoError(err)
}

func (s *MongoStore) BeginAudit(ctx context.Context, e AuditEvent) error {
	days, err := s.auditDays(ctx)
	if err != nil {
		return err
	}
	if err = e.begin(days); err != nil {
		return err
	}
	_, err = s.db.Collection(auditCollection).InsertOne(ctx, e)
	return mongoError(err)
}

func (s *MongoStore) FinishAudit(ctx context.Context, e AuditEvent) error {
	if err := e.validateResult(); err != nil {
		return err
	}
	result, err := s.db.Collection(auditCollection).UpdateOne(ctx, bson.M{"_id": e.RequestID, "outcome": "pending"},
		bson.M{"$set": bson.M{"outcome": e.Outcome, "resourceId": e.ResourceID, "revision": e.Revision}})
	if err != nil {
		return mongoError(err)
	}
	if result.MatchedCount != 1 {
		return ErrConflict
	}
	return nil
}

func (s *MongoStore) AuditHistory(ctx context.Context) (AuditHistory, error) {
	days, err := s.auditDays(ctx)
	if err != nil {
		return AuditHistory{}, err
	}
	opts := options.Find().SetSort(bson.D{{Key: "time", Value: -1}}).SetLimit(auditLimit)
	cursor, err := s.db.Collection(auditCollection).Find(ctx, bson.M{"expiresAt": bson.M{"$gt": time.Now()}}, opts)
	if err != nil {
		return AuditHistory{}, err
	}
	defer cursor.Close(ctx)
	history := AuditHistory{RetentionDays: days, Events: []AuditEvent{}}
	if err = cursor.All(ctx, &history.Events); err != nil {
		return AuditHistory{}, err
	}
	return history, nil
}
