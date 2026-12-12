package control

import (
	"context"
	"errors"
	"time"

	"cloud.google.com/go/firestore"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const mcpPrefix = "mlcmcp_"
const mcpTokens = "mcpTokens"

var ErrMCPDisabled = errors.New("MCP access is disabled")

type MCPStore interface {
	MCPEnabled(context.Context) (bool, error)
	SetMCPEnabled(context.Context, bool) error
	MCPTokens(context.Context) ([]Token, error)
	IssueMCPToken(context.Context, string, []Grant, time.Time, bool, bool) (Token, string, error)
	SetMCPTokenExpiry(context.Context, string, time.Time) error
	RevokeMCPToken(context.Context, string) error
	AuthenticateMCP(context.Context, string) (Token, error)
}

// ValidMCPKey checks the issued wire format without accessing the catalog.
func ValidMCPKey(raw string) bool { return bearerID(mcpPrefix, raw) != "" }

type mcpSettings struct {
	Enabled bool `firestore:"enabled" bson:"enabled"`
}

func (s *Store) MCPEnabled(ctx context.Context) (bool, error) {
	doc, err := s.db.Collection("settings").Doc("mcp").Get(ctx)
	if errors.Is(storedError(err), ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var row mcpSettings
	err = doc.DataTo(&row)
	return row.Enabled, err
}

func (s *Store) SetMCPEnabled(ctx context.Context, enabled bool) error {
	_, err := s.db.Collection("settings").Doc("mcp").Set(ctx, mcpSettings{Enabled: enabled})
	return storedError(err)
}

func (s *MongoStore) MCPEnabled(ctx context.Context) (bool, error) {
	var row mcpSettings
	err := s.db.Collection("settings").FindOne(ctx, bson.M{"_id": "mcp"}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return row.Enabled, err
}

func (s *MongoStore) SetMCPEnabled(ctx context.Context, enabled bool) error {
	_, err := s.db.Collection("settings").UpdateOne(ctx, bson.M{"_id": "mcp"}, bson.M{"$set": mcpSettings{Enabled: enabled}}, options.UpdateOne().SetUpsert(true))
	return mongoError(err)
}

func requireMCP(enabled bool, err error) error {
	if err != nil {
		return err
	}
	if !enabled {
		return ErrMCPDisabled
	}
	return nil
}

// Keep one timestamp precision for both stores. An expiration is exclusive.
func mcpExpiry(t time.Time) (time.Time, error) {
	t = t.UTC().Truncate(time.Millisecond)
	if !time.Now().Before(t) {
		return time.Time{}, ErrInvalid
	}
	return t, nil
}

func (s *Store) IssueMCPToken(ctx context.Context, label string, grants []Grant, expiry time.Time, allowDrafts, allowPublish bool) (Token, string, error) {
	end, err := mcpExpiry(expiry)
	if err != nil {
		return Token{}, "", err
	}
	if err := requireMCP(s.MCPEnabled(ctx)); err != nil {
		return Token{}, "", err
	}
	return s.issue(ctx, mcpTokens, mcpPrefix, Token{Label: label, Grants: grants, ExpiresAt: &end, AllowDrafts: allowDrafts, AllowPublish: allowPublish})
}

func (s *MongoStore) IssueMCPToken(ctx context.Context, label string, grants []Grant, expiry time.Time, allowDrafts, allowPublish bool) (Token, string, error) {
	end, err := mcpExpiry(expiry)
	if err != nil {
		return Token{}, "", err
	}
	if err := requireMCP(s.MCPEnabled(ctx)); err != nil {
		return Token{}, "", err
	}
	return s.issue(ctx, mcpTokens, mcpPrefix, Token{Label: label, Grants: grants, ExpiresAt: &end, AllowDrafts: allowDrafts, AllowPublish: allowPublish})
}

func (s *Store) MCPTokens(ctx context.Context) ([]Token, error) {
	return s.tokens(ctx, mcpTokens)
}

func (s *MongoStore) MCPTokens(ctx context.Context) ([]Token, error) {
	return mongoList[Token](ctx, s.db.Collection(mcpTokens), bson.M{"digest": 0})
}

func (s *Store) RevokeMCPToken(ctx context.Context, id string) error {
	return s.revoke(ctx, mcpTokens, id)
}

func (s *MongoStore) RevokeMCPToken(ctx context.Context, id string) error {
	return s.revoke(ctx, mcpTokens, id)
}

func (s *Store) AuthenticateMCP(ctx context.Context, raw string) (Token, error) {
	if err := requireMCP(s.MCPEnabled(ctx)); err != nil {
		return Token{}, err
	}
	return s.authenticate(ctx, mcpTokens, mcpPrefix, raw)
}

func (s *MongoStore) AuthenticateMCP(ctx context.Context, raw string) (Token, error) {
	if err := requireMCP(s.MCPEnabled(ctx)); err != nil {
		return Token{}, err
	}
	return s.authenticate(ctx, mcpTokens, mcpPrefix, raw)
}

func (s *Store) SetMCPTokenExpiry(ctx context.Context, id string, expiry time.Time) error {
	end, err := mcpExpiry(expiry)
	if err != nil || !tokenID.MatchString(id) {
		return ErrInvalid
	}
	ref := s.db.Collection(mcpTokens).Doc(id)
	err = s.db.RunTransaction(ctx, func(_ context.Context, tx *firestore.Transaction) error {
		doc, err := tx.Get(ref)
		if err != nil {
			return err
		}
		var current Token
		if err = doc.DataTo(&current); err != nil {
			return err
		}
		if current.Revoked || current.ExpiresAt == nil || !time.Now().Before(*current.ExpiresAt) {
			return ErrConflict
		}
		return tx.Update(ref, []firestore.Update{{Path: "expiresAt", Value: end}})
	})
	return storedError(err)
}

func (s *MongoStore) SetMCPTokenExpiry(ctx context.Context, id string, expiry time.Time) error {
	end, err := mcpExpiry(expiry)
	if err != nil || !tokenID.MatchString(id) {
		return ErrInvalid
	}
	c := s.db.Collection(mcpTokens)
	filter := bson.M{"_id": id, "revoked": false, "expiresAt": bson.M{"$gt": time.Now()}}
	result, err := c.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"expiresAt": end}})
	if err != nil {
		return mongoError(err)
	}
	if result.MatchedCount == 0 {
		return revisionResult(ctx, c, id, mongo.ErrNoDocuments)
	}
	return nil
}
