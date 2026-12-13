package control

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Covers checks only namespaces and field names. The gateway must separately
// check current revisions and collect approval for stale grants.
func (t Token) Covers(grants []Grant) bool {
	for _, g := range grants {
		i := slices.IndexFunc(t.Grants, func(old Grant) bool {
			return old.ConnectionID == g.ConnectionID && old.Database == g.Database && old.Collection == g.Collection
		})
		if i < 0 {
			return false
		}
		for _, field := range g.Fields {
			if !slices.Contains(t.Grants[i].Fields, field) {
				return false
			}
		}
	}
	return true
}

func (s *Store) GetReportingToken(ctx context.Context, id string) (Token, error) {
	if !tokenID.MatchString(id) {
		return Token{}, ErrInvalid
	}
	doc, err := s.db.Collection("tokens").Doc(id).Get(ctx)
	if err != nil {
		return Token{}, storedError(err)
	}
	var t Token
	err = doc.DataTo(&t)
	t.ID = id
	return t, err
}

func (s *MongoStore) GetReportingToken(ctx context.Context, id string) (Token, error) {
	if !tokenID.MatchString(id) {
		return Token{}, ErrInvalid
	}
	var t Token
	err := s.db.Collection("tokens").FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{"digest": 0})).Decode(&t)
	return t, mongoError(err)
}

func (s *Store) IssueReportingToken(ctx context.Context, label string, grants []Grant, expiry *time.Time, replaces string) (Token, string, error) {
	return issueReportingToken(ctx, s, Token{Label: label, Grants: grants, ExpiresAt: expiry, Replaces: replaces})
}

func (s *MongoStore) IssueReportingToken(ctx context.Context, label string, grants []Grant, expiry *time.Time, replaces string) (Token, string, error) {
	return issueReportingToken(ctx, s, Token{Label: label, Grants: grants, ExpiresAt: expiry, Replaces: replaces})
}

type reportingWriter interface {
	GetReportingToken(context.Context, string) (Token, error)
	issue(context.Context, string, string, Token) (Token, string, error)
	Revoke(context.Context, string) error
}

func issueReportingToken(ctx context.Context, s reportingWriter, t Token) (Token, string, error) {
	if t.Replaces == "" {
		return s.issue(ctx, "tokens", reportPrefix, t)
	}
	old, err := s.GetReportingToken(ctx, t.Replaces)
	if err != nil {
		return Token{}, "", err
	}
	if !old.Active(time.Now()) {
		return Token{}, "", ErrConflict
	}
	if !old.Covers(t.Grants) {
		return Token{}, "", ErrInvalid
	}
	if t.ExpiresAt == nil {
		t.ExpiresAt = old.ExpiresAt
	}
	next, key, err := s.issue(ctx, "tokens", reportPrefix, t)
	if err != nil {
		return Token{}, "", err
	}
	// Standalone MongoDB cannot atomically read and insert separate documents.
	// Only release the secret after checking for concurrent revocation or edits.
	check, err := s.GetReportingToken(ctx, t.Replaces)
	if err != nil || !check.Active(time.Now()) || !sameExpiry(check.ExpiresAt, old.ExpiresAt) {
		// A disconnected browser must not prevent cleanup of the unused key.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if revokeErr := s.Revoke(cleanup, next.ID); revokeErr != nil {
			return Token{}, "", revokeErr
		}
		if err != nil {
			return Token{}, "", err
		}
		return Token{}, "", ErrConflict
	}
	return next, key, nil
}

func sameExpiry(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
