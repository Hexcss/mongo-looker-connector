package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
)

type Grant struct {
	Fields       []string `json:"fields,omitempty" firestore:"fields,omitempty" bson:"fields"`
	ConnectionID string   `json:"connectionId" firestore:"connectionId" bson:"connectionId"`
	Database     string   `json:"database" firestore:"database" bson:"database"`
	Collection   string   `json:"collection" firestore:"collection" bson:"collection"`
	Generation   string   `json:"generation,omitempty" firestore:"generation" bson:"generation"`
}

type Token struct {
	Replaces     string     `json:"replaces,omitempty" firestore:"replaces,omitempty" bson:"replaces,omitempty"`
	AllowDrafts  bool       `json:"allowDrafts,omitempty" firestore:"allowDrafts,omitempty" bson:"allowDrafts,omitempty"`
	AllowPublish bool       `json:"allowPublish,omitempty" firestore:"allowPublish,omitempty" bson:"allowPublish,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty" firestore:"expiresAt,omitempty" bson:"expiresAt,omitempty"`
	// MCP is assigned by the authenticating endpoint, never read from a credential document.
	MCP       bool      `json:"-" firestore:"-" bson:"-"`
	ID        string    `json:"id" firestore:"-" bson:"_id"`
	Label     string    `json:"label" firestore:"label" bson:"label"`
	Grants    []Grant   `json:"grants" firestore:"grants" bson:"grants"`
	CreatedAt time.Time `json:"createdAt" firestore:"createdAt" bson:"createdAt"`
	Revoked   bool      `json:"revoked" firestore:"revoked" bson:"revoked"`
}

type tokenRecord struct {
	Token
	Digest []byte `firestore:"digest" json:"-"`
}

var tokenID = regexp.MustCompile(`^[0-9a-f]{32}$`)

const reportPrefix = "mlc_"

func newBearer(prefix string) (tokenRecord, string) {
	var id [16]byte
	var secret [32]byte
	rand.Read(id[:])
	rand.Read(secret[:])
	record := tokenRecord{Token: Token{ID: hex.EncodeToString(id[:])}}
	raw := prefix + record.ID + "." + base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(raw))
	record.Digest = hash[:]
	return record, raw
}

func bearerID(prefix, raw string) string {
	suffix, ok := strings.CutPrefix(raw, prefix)
	if !ok || len(suffix) != 32+1+43 || suffix[32] != '.' {
		return ""
	}
	id := suffix[:32]
	if !tokenID.MatchString(id) {
		return ""
	}
	if secret, err := base64.RawURLEncoding.Strict().DecodeString(suffix[33:]); err != nil || len(secret) != 32 {
		return ""
	}
	return id
}

// Active uses an exclusive expiration. Older reporting keys can have no expiry.
func (t Token) Active(now time.Time) bool {
	return !t.Revoked && (t.ExpiresAt == nil || now.Before(*t.ExpiresAt))
}

func (r tokenRecord) matches(raw string) bool {
	hash := sha256.Sum256([]byte(raw))
	return r.Active(time.Now()) &&
		subtle.ConstantTimeCompare(r.Digest, hash[:]) == 1
}

func validateGrants(label string, grants []Grant) error {
	if !validName(label) || len(label) > 128 || len(grants) == 0 || len(grants) > 256 {
		return ErrInvalid
	}
	seen := make(map[[3]string]bool, len(grants))
	for _, g := range grants {
		key := [3]string{g.ConnectionID, g.Database, g.Collection}
		if !validName(g.Database) || !validName(g.Collection) || !validName(g.Generation) || seen[key] {
			return ErrInvalid
		}
		if g.ConnectionID == DatasetConnection {
			if g.Database != DatasetDatabase || !connectionID.MatchString(g.Collection) || len(g.Fields) == 0 || len(g.Fields) > 256 {
				return ErrInvalid
			}
			names := map[string]bool{}
			for _, name := range g.Fields {
				if !validName(name) || len(name) > 512 || names[name] {
					return ErrInvalid
				}
				names[name] = true
			}
		} else if !connectionID.MatchString(g.ConnectionID) || len(g.Fields) != 0 {
			return ErrInvalid
		}
		seen[key] = true
	}
	return nil
}

func (s *Store) Issue(ctx context.Context, label string, grants []Grant) (Token, string, error) {
	return s.issue(ctx, "tokens", reportPrefix, Token{Label: label, Grants: grants})
}

func newTokenRecord(prefix string, token Token, precision time.Duration) (tokenRecord, string, error) {
	if err := validateGrants(token.Label, token.Grants); err != nil {
		return tokenRecord{}, "", err
	}
	if (token.AllowDrafts || token.AllowPublish) && (prefix != mcpPrefix || !slices.ContainsFunc(token.Grants, func(g Grant) bool { return g.ConnectionID != DatasetConnection })) {
		return tokenRecord{}, "", ErrInvalid
	}
	if token.ExpiresAt != nil {
		end, err := tokenExpiry(*token.ExpiresAt)
		if err != nil {
			return tokenRecord{}, "", err
		}
		token.ExpiresAt = &end
	}
	row, raw := newBearer(prefix)
	token.ID = row.ID
	token.CreatedAt = time.Now().UTC().Truncate(precision)
	row.Token = token
	return row, raw, nil
}

func (s *Store) issue(ctx context.Context, collection, prefix string, token Token) (Token, string, error) {
	row, raw, err := newTokenRecord(prefix, token, time.Microsecond)
	if err != nil {
		return Token{}, "", err
	}
	_, err = s.db.Collection(collection).Doc(row.ID).Create(ctx, row)
	if err != nil {
		return Token{}, "", storedError(err)
	}
	return row.Token, raw, nil
}

func (s *Store) Tokens(ctx context.Context) ([]Token, error) {
	return s.tokens(ctx, "tokens")
}

func (s *Store) tokens(ctx context.Context, collection string) ([]Token, error) {
	return documentList(ctx, s.db.Collection(collection), func(doc *firestore.DocumentSnapshot) (Token, error) {
		var t Token
		err := doc.DataTo(&t)
		t.ID = doc.Ref.ID
		return t, err
	})
}

func (s *Store) Revoke(ctx context.Context, id string) error {
	return s.revoke(ctx, "tokens", id)
}

func (s *Store) revoke(ctx context.Context, collection, id string) error {
	if !tokenID.MatchString(id) {
		return ErrInvalid
	}
	_, err := s.db.Collection(collection).Doc(id).Update(ctx, []firestore.Update{{Path: "revoked", Value: true}})
	return storedError(err)
}

func (s *Store) Authenticate(ctx context.Context, raw string) (Token, error) {
	return s.authenticate(ctx, "tokens", reportPrefix, raw)
}

func (s *Store) authenticate(ctx context.Context, collection, prefix, raw string) (Token, error) {
	id := bearerID(prefix, raw)
	if id == "" {
		return Token{}, ErrUnauthorized
	}
	doc, err := s.db.Collection(collection).Doc(id).Get(ctx)
	if errors.Is(storedError(err), ErrNotFound) {
		return Token{}, ErrUnauthorized
	}
	if err != nil {
		return Token{}, err
	}
	var row tokenRecord
	if err := doc.DataTo(&row); err != nil {
		return Token{}, err
	}
	row.MCP = prefix == mcpPrefix
	if (row.MCP && row.ExpiresAt == nil) || !row.matches(raw) {
		return Token{}, ErrUnauthorized
	}
	row.ID = id
	return row.Token, nil
}
