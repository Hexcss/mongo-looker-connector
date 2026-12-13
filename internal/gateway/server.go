package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const requestLimit = 256 << 10

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, route := s.mux.Handler(r)
	// ServeMux can return a cleaned request path for a redirect. Only log
	// registered method-qualified route templates.
	method, _, _ := strings.Cut(route, " ")
	switch method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		route = "unmatched"
	}
	diagnostic.Serve(w, r, "gateway", route, &s.pools, s.serve)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.RawQuery != "" && r.URL.Path != "/api/v1/collections" {
		invalidRequest(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if r.URL.Path != "/mcp" && (len(r.Header.Values("X-MLC-MCP-Token")) != 0 || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer mlcmcp_")) {
		fail(w, http.StatusUnauthorized, "unauthorized", "MCP credentials are only accepted at /mcp.")
		return
	}
	if s.admin != nil && r.URL.Path != "/health" && r.URL.Path != "/ready" && r.URL.Path != "/version" && r.URL.Path != "/mcp" {
		var ok bool
		r, ok = s.authorize(w, r)
		if !ok {
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes(version, revision string) {
	mcp := s.mcpHandler(version)
	s.mux.Handle("POST /mcp", mcp)
	s.mux.Handle("GET /mcp", mcp)
	s.mux.HandleFunc("GET /ready", s.readiness)
	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]string{"version": version, "revision": revision})
	})
	s.mux.HandleFunc("GET /api/v1/connections", s.listConnections)
	s.mux.HandleFunc("GET /api/v1/connections/{id}/databases", s.listDatabases)
	s.mux.HandleFunc("GET /api/v1/collections", s.listCollections)
	s.mux.HandleFunc("POST /api/v1/schema", s.report)
	s.mux.HandleFunc("POST /api/v1/query", s.report)
}

func (s *Server) listConnections(w http.ResponseWriter, r *http.Request) {
	ids, err := s.visibleIDs(r)
	if err != nil {
		controlError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string][]string{"connections": ids})
}

func (c connection) operationContext(parent context.Context, database string) (context.Context, context.CancelFunc) {
	if len(c.endpoints) > 0 {
		databases := make(map[string]engine.ReferenceDatabase, len(c.databases))
		for name := range c.databases {
			endpoint := c.endpoint(name)
			databases[name] = engine.ReferenceDatabase{Database: endpoint.client.Database(name), Preference: endpoint.readPreference, Timeout: endpoint.timeout}
		}
		parent = engine.WithReferenceDatabases(parent, databases)
	}
	if timeout := c.endpoint(database).timeout; timeout > 0 {
		return context.WithTimeout(parent, timeout)
	}
	return context.WithCancel(parent)
}

// The Go driver turns a visible deadline into maxTimeMS. Firestore rejects
// that option on discovery commands. Done and Err still enforce the deadline
// and propagate client disconnects to in-flight driver I/O.
type discoveryContext struct{ context.Context }

func (discoveryContext) Deadline() (time.Time, bool) { return time.Time{}, false }

func (s *Server) listDatabases(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == control.DatasetConnection {
		s.datasetNamespaces(w, r, true)
		return
	}
	c, closeClient, err := s.resolve(r, r.PathValue("id"), "", "", nil)
	if err != nil {
		controlError(w, err)
		return
	}
	defer closeClient()
	// A provider can expose one hostname per database. Discover only through
	// endpoints for which this principal has at least one collection grant.
	clients := make(map[*mongo.Client][]string)
	for name := range c.databases {
		client := c.database(name).Client()
		clients[client] = append(clients[client], name)
	}
	names := []string{}
	for client, visible := range clients {
		ctx, cancel := c.operationContext(r.Context(), visible[0])
		found, err := client.ListDatabaseNames(discoveryContext{ctx}, bson.D{})
		cancel()
		if err != nil {
			operationError(w, ctx, err)
			return
		}
		for _, name := range found {
			if slices.Contains(visible, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	reply(w, http.StatusOK, map[string][]string{"databases": names})
}

func (s *Server) listCollections(w http.ResponseWriter, r *http.Request) {
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params) != 2 || len(params["connectionId"]) != 1 || len(params["database"]) != 1 ||
		!reportConnectionID(params.Get("connectionId")) || !validName(params.Get("database")) {
		invalidRequest(w)
		return
	}
	db := params.Get("database")
	if params.Get("connectionId") == control.DatasetConnection {
		if db != control.DatasetDatabase {
			notConfigured(w)
			return
		}
		s.datasetNamespaces(w, r, false)
		return
	}
	c, closeClient, err := s.resolve(r, params.Get("connectionId"), db, "", nil)
	if err != nil {
		controlError(w, err)
		return
	}
	defer closeClient()
	allowed := c.databases[db]
	if allowed == nil {
		notConfigured(w)
		return
	}
	parent, cancel := c.operationContext(r.Context(), db)
	defer cancel()
	ctx := discoveryContext{parent}
	database := c.database(db)
	opts := options.ListCollections().SetNameOnly(true)
	cursor, err := database.ListCollections(ctx, bson.D{}, opts)
	var commandErr mongo.CommandError
	if errors.As(err, &commandErr) && commandErr.Code == 13 {
		// MongoDB permits find-only identities to list their own collections
		// with this flag. Firestore accepts the initial name-only command.
		cursor, err = database.ListCollections(ctx, bson.D{}, opts.SetAuthorizedCollections(true))
	}
	if err != nil {
		operationError(w, ctx, err)
		return
	}
	defer cursor.Close(ctx)
	names := []string{}
	for cursor.Next(ctx) {
		var item struct{ Name string }
		if err := cursor.Decode(&item); err != nil {
			operationError(w, ctx, err)
			return
		}
		if _, ok := slices.BinarySearch(allowed, item.Name); ok {
			names = append(names, item.Name)
		}
	}
	if err := cursor.Err(); err != nil {
		operationError(w, ctx, err)
		return
	}
	slices.Sort(names)
	reply(w, http.StatusOK, map[string][]string{"collections": names})
}

type reportRequest struct {
	chartOrder *bool
	connection string
	database   string
	collection string
	pipeline   json.RawMessage
	fields     []string
	dateRange  *engine.DateRange
	filters    map[string]json.RawMessage
	dimensions engine.DimensionFilters
}

// Decode the envelope separately from the pipeline. Each key must appear
// exactly once at most, with its documented case and a non-null value.
func parseReport(body []byte) (reportRequest, error) {
	var req reportRequest
	var rawDates json.RawMessage
	fields := map[string]any{
		"connectionId": &req.connection, "database": &req.database, "collection": &req.collection,
		"chartOrder": &req.chartOrder, "pipeline": &req.pipeline, "fields": &req.fields, "dateRange": &rawDates, "filters": &req.filters, "dimensionFilters": &req.dimensions,
	}
	if err := decodeReportObject(body, fields); err != nil {
		return req, err
	}
	if rawDates != nil {
		dates := new(engine.DateRange)
		keys := map[string]any{"field": &dates.Field, "startDate": &dates.StartDate, "endDate": &dates.EndDate}
		if err := decodeReportObject(rawDates, keys); err != nil || len(keys) != 0 {
			return req, engine.ErrInvalid
		}
		req.dateRange = dates
	}
	if (fields["chartOrder"] == nil && (req.chartOrder == nil || req.connection != control.DatasetConnection)) || (fields["dimensionFilters"] == nil && len(req.dimensions) == 0) || (fields["filters"] == nil && (req.filters == nil || req.connection != control.DatasetConnection)) || !reportConnectionID(req.connection) || !validName(req.database) || !validName(req.collection) ||
		(fields["fields"] == nil && req.fields == nil) || (len(req.pipeline) > 0 && req.pipeline[0] != '[') {
		return req, engine.ErrInvalid
	}
	return req, nil
}

func decodeReportObject(body []byte, fields map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') || !utf8.Valid(body) {
		return engine.ErrInvalid
	}
	for dec.More() {
		rawKey, err := dec.Token()
		key, ok := rawKey.(string)
		dest := fields[key]
		if err != nil || !ok || dest == nil || dec.Decode(dest) != nil {
			return engine.ErrInvalid
		}
		delete(fields, key)
	}
	if closeToken, err := dec.Token(); err != nil || closeToken != json.Delim('}') || dec.Decode(new(any)) != io.EOF {
		return engine.ErrInvalid
	}
	return nil
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Use application/json.")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "limit_exceeded", "Request exceeds the size limit.")
		} else {
			invalidRequest(w)
		}
		return
	}
	req, err := parseReport(body)
	if err != nil || ((req.chartOrder != nil || req.dimensions != nil) && r.Pattern != "POST /api/v1/query") || (req.dateRange != nil && r.Pattern != "POST /api/v1/query" && !(r.Pattern == "POST /api/v1/admin/preview" && req.connection == control.DatasetConnection)) {
		invalidRequest(w)
		return
	}
	if r.Pattern == "POST /api/v1/schema" {
		w.Header().Set("X-MLC-Dimension-Filters", "1")
	}
	if req.connection == control.DatasetConnection {
		s.datasetReport(w, r, req)
		return
	}
	c, closeClient, err := s.resolve(r, req.connection, req.database, req.collection, req.pipeline)
	if err != nil {
		controlError(w, err)
		return
	}
	defer closeClient()
	coll := c.database(req.database).Collection(req.collection)
	ctx, cancel := c.operationContext(r.Context(), req.database)
	defer cancel()
	if r.Pattern == "POST /api/v1/schema" {
		fields, err := engine.Schema(ctx, coll, req.pipeline)
		if err != nil {
			operationError(w, ctx, err)
			return
		}
		reply(w, http.StatusOK, map[string][]engine.Field{"fields": fields})
		return
	}
	var result engine.Result
	if r.Pattern == "POST /api/v1/admin/preview" {
		result, err = engine.Preview(ctx, coll, req.pipeline, req.fields)
	} else {
		result, err = engine.Query(ctx, coll, req.pipeline, req.fields, req.dateRange, req.dimensions...)
	}
	if err != nil {
		operationError(w, ctx, err)
		return
	}
	reply(w, http.StatusOK, result)
}

func reply(w http.ResponseWriter, status int, value any) {
	// Marshal before writing headers so encoding failures cannot send a partial JSON response.
	data, err := json.Marshal(value)
	if err != nil {
		fail(w, http.StatusInternalServerError, "encoding_error", "Unable to encode the response.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	diagnostic.Fail(w, status, code, message, "", 0)
}

func invalidRequest(w http.ResponseWriter) {
	fail(w, http.StatusBadRequest, "invalid_request", "Invalid request or unsupported pipeline.")
}

func notConfigured(w http.ResponseWriter) {
	fail(w, http.StatusNotFound, "not_found", "Connection or namespace is unavailable.")
}

func operationError(w http.ResponseWriter, ctx context.Context, err error) {
	if pipelineFailure(w, err) {
		return
	}
	switch {
	case errors.Is(err, engine.ErrInvalid):
		invalidRequest(w)
	case errors.Is(err, engine.ErrLimit):
		fail(w, http.StatusRequestEntityTooLarge, "limit_exceeded", "Report exceeds a gateway limit.")
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || mongo.IsTimeout(err):
		fail(w, http.StatusGatewayTimeout, "timeout", "Database operation timed out. Narrow the filter or inspect the indexes with Explain.")
	default:
		var command mongo.CommandError
		switch {
		case errors.As(err, &command) && (command.Code == 13 || command.Code == 18):
			diagnostic.Fail(w, http.StatusBadGateway, "database_error", "The database rejected the gateway credentials or read permissions. Ask an owner to check the connection.", "database_access", 0)
		case mongo.IsNetworkError(err):
			diagnostic.Fail(w, http.StatusBadGateway, "database_error", "The gateway could not reach the database. Check the connection and network, then retry.", "database_network", 0)
		default:
			fail(w, http.StatusBadGateway, "database_error", "The database could not run the operation. Check stage arguments and source field types.")
		}
	}
}
