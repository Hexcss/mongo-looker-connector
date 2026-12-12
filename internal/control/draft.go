package control

import (
	"context"
	"errors"
	"slices"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Drafts are workspace documents. They are never exposed by the reporting catalog.
type QueryDraft struct {
	ID               string     `json:"id" firestore:"id" bson:"_id"`
	Name             string     `json:"name" firestore:"name" bson:"name"`
	ConnectionID     string     `json:"connectionId" firestore:"connectionId" bson:"connectionId"`
	Database         string     `json:"database" firestore:"database" bson:"database"`
	Collection       string     `json:"collection" firestore:"collection" bson:"collection"`
	PipelineText     string     `json:"pipelineText,omitempty" firestore:"pipelineText" bson:"pipelineText"`
	SourceGeneration string     `json:"-" firestore:"sourceGeneration" bson:"sourceGeneration"`
	CreatorID        string     `json:"creatorId,omitempty" firestore:"creatorId,omitempty" bson:"creatorId,omitempty"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty" firestore:"expiresAt,omitempty" bson:"expiresAt,omitempty"`
	WorkspaceSlot    int        `json:"-" firestore:"-" bson:"workspaceSlot"`
	CreatorSlot      int        `json:"-" firestore:"-" bson:"creatorSlot"`
	CreatedAt        time.Time  `json:"createdAt" firestore:"createdAt" bson:"createdAt"`
}

const (
	draftListLimit = 50
	draftKeyLimit  = 10
	draftRetention = 30 * 24 * time.Hour
)

var ErrDraftQuota = errors.New("draft quota reached")

func (d *QueryDraft) prepare() error {
	if d.ID == "" || d.CreatorID == "" {
		return ErrInvalid
	}
	d.CreatedAt = time.Now().UTC()
	end := d.CreatedAt.Add(draftRetention)
	d.ExpiresAt = &end
	return nil
}

func (d QueryDraft) expired(now time.Time) bool {
	return d.ExpiresAt != nil && !now.Before(*d.ExpiresAt)
}

// Check both limits and save the draft in the same Firestore transaction.
// A single guard serializes concurrent admissions even in an empty collection.
// Only the small draft metadata projection is read, never the saved pipelines.
func (s *Store) SaveQueryDraft(ctx context.Context, d QueryDraft) error {
	if err := d.prepare(); err != nil {
		return err
	}
	drafts := s.db.Collection("queryDrafts")
	ref := drafts.Doc(d.ID)
	guard := s.db.Collection("settings").Doc("queryDraftQuota")
	err := s.db.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		existing, err := tx.Get(ref)
		if err == nil {
			var previous QueryDraft
			if err := existing.DataTo(&previous); err != nil {
				return err
			}
			if !previous.expired(d.CreatedAt) {
				return nil
			}
		} else if status.Code(err) != codes.NotFound {
			return err
		}
		if _, err := tx.Get(guard); err != nil && status.Code(err) != codes.NotFound {
			return err
		}
		// Up to one workspace of expired records can await asynchronous TTL deletion.
		iter := tx.Documents(drafts.Select("creatorId", "expiresAt").Limit(2 * draftListLimit))
		defer iter.Stop()
		var expired []*firestore.DocumentRef
		var total, author int
		for {
			doc, err := iter.Next()
			if err == iterator.Done {
				break
			}
			if err != nil {
				return err
			}
			var row QueryDraft
			if err := doc.DataTo(&row); err != nil {
				return err
			}
			if row.expired(d.CreatedAt) {
				if doc.Ref.ID != d.ID {
					expired = append(expired, doc.Ref)
				}
				continue
			}
			total++
			if row.CreatorID == d.CreatorID {
				author++
			}
			if total >= draftListLimit || author >= draftKeyLimit {
				return ErrDraftQuota
			}
		}
		for _, ref := range expired {
			if err := tx.Delete(ref); err != nil {
				return err
			}
		}
		if err := tx.Set(guard, map[string]any{"updatedAt": firestore.ServerTimestamp}); err != nil {
			return err
		}
		return tx.Set(ref, d)
	})
	return storedError(err)
}

func (s *Store) GetQueryDraft(ctx context.Context, id string) (QueryDraft, error) {
	doc, err := s.db.Collection("queryDrafts").Doc(id).Get(ctx)
	if err != nil {
		return QueryDraft{}, storedError(err)
	}
	var d QueryDraft
	err = doc.DataTo(&d)
	if err == nil && d.expired(time.Now()) {
		return QueryDraft{}, ErrNotFound
	}
	return d, err
}

func (s *Store) QueryDrafts(ctx context.Context) ([]QueryDraft, error) {
	iter := s.db.Collection("queryDrafts").Select("id", "name", "connectionId", "database", "collection", "createdAt", "creatorId", "expiresAt").OrderBy("createdAt", firestore.Desc).Limit(2 * draftListLimit).Documents(ctx)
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
		if !d.expired(time.Now()) {
			drafts = append(drafts, d)
			if len(drafts) == draftListLimit {
				return drafts, nil
			}
		}
	}
}

func (s *Store) DeleteQueryDraft(ctx context.Context, id string) error {
	_, err := s.db.Collection("queryDrafts").Doc(id).Delete(ctx)
	return storedError(err)
}

// Standalone MongoDB uses one insert with two unique slot indexes. Legacy
// records have no slots and reserve the head of the global range until removed.
func assignDraftSlots(rows []QueryDraft, d *QueryDraft) error {
	if len(rows) >= draftListLimit {
		return ErrDraftQuota
	}
	var global [draftListLimit]bool
	var author [draftKeyLimit]bool
	legacy := 0
	for _, row := range rows {
		if row.CreatorID == "" {
			legacy++
			continue
		}
		if row.WorkspaceSlot < 0 || row.WorkspaceSlot >= len(global) || row.CreatorSlot < 0 || row.CreatorSlot >= len(author) {
			return ErrInvalid
		}
		global[row.WorkspaceSlot] = true
		if row.CreatorID == d.CreatorID {
			author[row.CreatorSlot] = true
		}
	}
	globalOffset := slices.Index(global[legacy:], false)
	creatorSlot := slices.Index(author[:], false)
	if globalOffset < 0 || creatorSlot < 0 {
		return ErrDraftQuota
	}
	d.WorkspaceSlot = legacy + globalOffset
	d.CreatorSlot = creatorSlot
	return nil
}

func (s *MongoStore) SaveQueryDraft(ctx context.Context, d QueryDraft) error {
	if err := d.prepare(); err != nil {
		return err
	}
	c := s.db.Collection("queryDrafts")
	// TTL deletion runs asynchronously. An expired record must release its slots
	// immediately, including when a retry has the same deterministic document ID.
	if _, err := c.DeleteMany(ctx, bson.M{"expiresAt": bson.M{"$lte": d.CreatedAt}}); err != nil {
		return err
	}
	for {
		err := c.FindOne(ctx, bson.M{"_id": d.ID}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
		if err == nil {
			return nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		opts := options.Find().SetLimit(draftListLimit).SetProjection(bson.M{"creatorId": 1, "creatorSlot": 1, "workspaceSlot": 1})
		cur, err := c.Find(ctx, bson.M{}, opts)
		if err != nil {
			return err
		}
		var rows []QueryDraft
		if err := cur.All(ctx, &rows); err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID == d.ID {
				return nil
			}
		}
		if err := assignDraftSlots(rows, &d); err != nil {
			return err
		}
		_, err = c.InsertOne(ctx, d)
		if !mongo.IsDuplicateKeyError(err) {
			return err
		}
		// A concurrent save won the ID or one of the proposed slots. Re-read both.
	}
}

func activeDrafts(now time.Time) bson.M {
	return bson.M{"$or": bson.A{bson.M{"expiresAt": bson.M{"$exists": false}}, bson.M{"expiresAt": bson.M{"$gt": now}}}}
}

func (s *MongoStore) GetQueryDraft(ctx context.Context, id string) (QueryDraft, error) {
	var d QueryDraft
	filter := activeDrafts(time.Now())
	filter["_id"] = id
	err := s.db.Collection("queryDrafts").FindOne(ctx, filter).Decode(&d)
	return d, mongoError(err)
}

func (s *MongoStore) QueryDrafts(ctx context.Context) ([]QueryDraft, error) {
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(draftListLimit).SetProjection(bson.M{"pipelineText": 0, "sourceGeneration": 0})
	cur, err := s.db.Collection("queryDrafts").Find(ctx, activeDrafts(time.Now()), opts)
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
