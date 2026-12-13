package gateway

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// A source outage must never keep unrelated workspaces from serving reports.
func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.admin != nil && s.admin.store.Ready(ctx) != nil {
		fail(w, 503, "catalog_unavailable", "The configuration catalog is unavailable.")
		return
	}
	reply(w, 200, map[string]string{"status": "ready"})
}

// Bound work even if URI parsing blocks in an SRV resolver beyond its deadline.
var sourceProbes = make(chan struct{}, 4)

func (s *Server) testConnection(w http.ResponseWriter, r *http.Request) {
	var body *struct{}
	if !adminBody(w, r, &body) {
		return
	}
	if body == nil {
		invalidRequest(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	meta, err := s.record(ctx, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, control.ErrNotFound) {
			notConfigured(w)
		} else {
			fail(w, 503, "catalog_unavailable", "The configuration catalog is unavailable.")
		}
		return
	}
	select {
	case sourceProbes <- struct{}{}:
	default:
		fail(w, 429, "test_busy", "Too many connection tests are running. Try again shortly.")
		return
	}
	done := make(chan bool, 1)
	go func() {
		defer func() { <-sourceProbes }()
		done <- s.checkSource(ctx, meta)
	}()
	select {
	case ok := <-done:
		if ok && ctx.Err() == nil {
			reply(w, 200, map[string]any{"status": "ready", "databases": len(meta.Databases)})
			return
		}
	case <-ctx.Done():
	}
	fail(w, 503, "source_unavailable", "Could not read the source. Check network access, credentials and read permissions.")
}

func (s *Server) checkSource(ctx context.Context, meta control.Connection) bool {
	c, closeClient, err := s.openRecord(ctx, meta, meta.Databases)
	if err != nil {
		return false
	}
	defer closeClient()
	// Test each database's actual endpoint using one configured collection.
	// Return only a constant to the driver. Empty collections are valid.
	probe := mongo.Pipeline{
		{{Key: "$limit", Value: 1}},
		{{Key: "$project", Value: bson.D{{Key: "_id", Value: 0}, {Key: "ok", Value: bson.D{{Key: "$literal", Value: true}}}}}},
	}
	for db, names := range c.databases {
		if len(names) == 0 || ctx.Err() != nil {
			return false
		}
		op, cancel := c.operationContext(ctx, db)
		cursor, err := c.database(db).Collection(names[0]).Aggregate(op, probe, options.Aggregate().SetAllowDiskUse(false))
		if err == nil {
			err = cursor.Close(op)
		}
		cancel()
		if err != nil {
			return false
		}
	}
	return len(c.databases) > 0
}
