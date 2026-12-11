package control

import (
	"context"
	"errors"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Drafts are workspace documents. They are never exposed by the reporting catalog.
type QueryDraft struct {
	ID               string    `json:"id" firestore:"id" bson:"_id"`
	Name             string    `json:"name" firestore:"name" bson:"name"`
	ConnectionID     string    `json:"connectionId" firestore:"connectionId" bson:"connectionId"`
	Database         string    `json:"database" firestore:"database" bson:"database"`
	Collection       string    `json:"collection" firestore:"collection" bson:"collection"`
	PipelineText     string    `json:"pipelineText,omitempty" firestore:"pipelineText" bson:"pipelineText"`
	SourceGeneration string    `json:"-" firestore:"sourceGeneration" bson:"sourceGeneration"`
	CreatedAt        time.Time `json:"createdAt" firestore:"createdAt" bson:"createdAt"`
}

const draftListLimit = 50

// IDs are deterministic over the authenticated author, source generation and
// full draft. A retried create therefore leaves the first copy and date intact.
func (s *Store) SaveQueryDraft(ctx context.Context, d QueryDraft) error {
	_, err := s.db.Collection("queryDrafts").Doc(d.ID).Create(ctx, d)
	if status.Code(err) == codes.AlreadyExists {
		return nil
	}
	return storedError(err)
}

func (s *Store) GetQueryDraft(ctx context.Context, id string) (QueryDraft, error) {
	doc, err := s.db.Collection("queryDrafts").Doc(id).Get(ctx)
	if err != nil {
		return QueryDraft{}, storedError(err)
	}
	var d QueryDraft
	err = doc.DataTo(&d)
	return d, err
}

func (s *Store) QueryDrafts(ctx context.Context) ([]QueryDraft, error) {
	iter := s.db.Collection("queryDrafts").Select("id", "name", "connectionId", "database", "collection", "createdAt").OrderBy("createdAt", firestore.Desc).Limit(draftListLimit).Documents(ctx)
	defer iter.Stop()
	drafts := []QueryDraft{}
	for {
		doc, err := iter.Next()
		if err == iterator.Done {
			return drafts, nil
		}
		if err != nil {
			return nil, err
		}
		var d QueryDraft
		if err := doc.DataTo(&d); err != nil {
			return nil, err
		}
		drafts = append(drafts, d)
	}
}

func (s *Store) DeleteQueryDraft(ctx context.Context, id string) error {
	_, err := s.db.Collection("queryDrafts").Doc(id).Delete(ctx)
	return storedError(err)
}

func (s *MongoStore) SaveQueryDraft(ctx context.Context, d QueryDraft) error {
	_, err := s.db.Collection("queryDrafts").InsertOne(ctx, d)
	if errors.Is(mongoError(err), ErrConflict) {
		return nil
	}
	return mongoError(err)
}

func (s *MongoStore) GetQueryDraft(ctx context.Context, id string) (QueryDraft, error) {
	var d QueryDraft
	err := s.db.Collection("queryDrafts").FindOne(ctx, bson.M{"_id": id}).Decode(&d)
	return d, mongoError(err)
}

func (s *MongoStore) QueryDrafts(ctx context.Context) ([]QueryDraft, error) {
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(draftListLimit).SetProjection(bson.M{"pipelineText": 0, "sourceGeneration": 0})
	cur, err := s.db.Collection("queryDrafts").Find(ctx, bson.M{}, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	drafts := []QueryDraft{}
	err = cur.All(ctx, &drafts)
	return drafts, err
}
func (s *MongoStore) DeleteQueryDraft(ctx context.Context, id string) error {
	_, err := s.db.Collection("queryDrafts").DeleteOne(ctx, bson.M{"_id": id})
	return mongoError(err)
}
