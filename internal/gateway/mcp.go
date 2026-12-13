package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Remote agents authenticate on each request. The hosted proxy uses the
// separate header because Cloud Run owns the upstream Authorization header.
func mcpCredential(h http.Header) string {
	keys, auth := h.Values("X-MLC-MCP-Token"), h.Values("Authorization")
	if len(keys) > 1 || len(auth) > 1 || len(h.Values("X-MLC-Admin-Assertion")) != 0 ||
		len(h.Values("X-MLC-Hosted-Session")) != 0 || len(h.Values("X-MLC-Token")) != 0 {
		return ""
	}
	bearer, bearerAuth := strings.CutPrefix(h.Get("Authorization"), "Bearer ")
	if len(auth) != 0 && !bearerAuth {
		return ""
	}
	if len(keys) == 1 {
		// An optional transport ID token conveys no application permissions.
		if len(auth) != 0 && !(strings.HasPrefix(bearer, "eyJ") && strings.Count(bearer, ".") == 2) {
			return ""
		}
		bearer = keys[0]
	}
	if !control.ValidMCPKey(bearer) {
		return ""
	}
	return bearer
}

type mcpRequestKey struct{}

type mcpRequest struct {
	ctx context.Context
	id  string
}

type mcpPermissions uint8

const (
	mcpRead    mcpPermissions = 0
	mcpDraft   mcpPermissions = 1
	mcpPublish mcpPermissions = 2
)

func toolPermissions(token *control.Token) mcpPermissions {
	var permissions mcpPermissions
	if token != nil && token.AllowDrafts {
		permissions |= mcpDraft
	}
	if token != nil && token.AllowPublish {
		permissions |= mcpPublish
	}
	return permissions
}

func (s *Server) mcpHandler(version string) http.Handler {
	canonicalOrigin := os.Getenv("MLC_MCP_ORIGIN")
	validOrigin := canonicalOrigin == "" || gatewayOrigin.MatchString(canonicalOrigin)
	checks := make(chan struct{}, 4)
	servers := make(map[mcpPermissions]*mcp.Server, 4)
	for _, permissions := range []mcpPermissions{mcpRead, mcpDraft, mcpPublish, mcpDraft | mcpPublish} {
		servers[permissions] = s.mcpServer(version, permissions)
	}
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return servers[toolPermissions(reportToken(r))]
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: requestLimit, PropagateRequestCancellation: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.admin == nil {
			http.NotFound(w, r)
			return
		}
		if origins := r.Header.Values("Origin"); len(origins) != 0 {
			scheme := "http://"
			if r.TLS != nil {
				scheme = "https://"
			}
			expected := scheme + r.Host
			if canonicalOrigin != "" {
				expected = canonicalOrigin
			}
			if len(origins) != 1 || origins[0] != expected || !validOrigin {
				fail(w, http.StatusForbidden, "forbidden", "The MCP request origin is unavailable.")
				return
			}
		}
		raw := mcpCredential(r.Header)
		if raw == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp"`)
			fail(w, http.StatusUnauthorized, "unauthorized", "Supply one MCP access key.")
			return
		}
		select {
		case checks <- struct{}{}:
		default:
			w.Header().Set("Retry-After", "1")
			fail(w, 429, "rate_limited", "Too many MCP authentication attempts. Try again shortly.")
			return
		}
		token, err := s.admin.store.AuthenticateMCP(r.Context(), raw)
		<-checks
		switch {
		case errors.Is(err, control.ErrMCPDisabled):
			notConfigured(w)
			return
		case errors.Is(err, control.ErrUnauthorized), err == nil && (!token.MCP || token.ID == "" || len(token.Grants) == 0):
			w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp", error="invalid_token"`)
			fail(w, http.StatusUnauthorized, "unauthorized", "The MCP key is invalid, expired or revoked.")
			return
		case err != nil:
			controlError(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), tokenContextKey{}, &token)
		ctx = context.WithValue(ctx, mcpRequestKey{}, mcpRequest{ctx: ctx, id: w.Header().Get(diagnostic.RequestID)})
		r = r.Clone(ctx)
		r.Header.Del("X-MLC-MCP-Token")
		r.Header.Del("Authorization")
		r.Header.Del("Cookie")
		w.Header().Set("X-MLC-MCP-Authorized", "true")
		// Older MCP clients can omit the version header and request legacy
		// JSON-RPC batches. Bound each HTTP request to one gateway operation.
		if r.Method == http.MethodPost && r.Header.Get("MCP-Protocol-Version") < "2025-06-18" {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestLimit))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					fail(w, 413, "limit_exceeded", "Request exceeds the size limit.")
				} else {
					invalidRequest(w)
				}
				return
			}
			if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
				fail(w, 400, "invalid_request", "Send one MCP message per HTTP request.")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		transport.ServeHTTP(w, r)
	})
}

// These types also supply MCP's input JSON Schemas. Execute the original JSON
// for pipelines: a Go map cannot preserve the order of compound sort keys.
type mcpConnectionArgs struct {
	ConnectionID string `json:"connectionId" jsonschema:"A connection ID returned by list_connections."`
}
type mcpDatabaseArgs struct {
	mcpConnectionArgs
	Database string `json:"database"`
}
type mcpPipelineArgs struct {
	mcpDatabaseArgs
	Collection string           `json:"collection"`
	Pipeline   []map[string]any `json:"pipeline,omitempty" jsonschema:"Read-only MongoDB aggregation stages in execution order. Omit for a published dataset."`
}
type mcpQueryArgs struct {
	mcpPipelineArgs
	Fields    []string       `json:"fields" jsonschema:"One or more output field names from get_schema in the desired column order."`
	Filters   map[string]any `json:"filters,omitempty" jsonschema:"Exact scalar matches on granted published dataset fields."`
	DateRange *struct {
		Field     string `json:"field"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
	} `json:"dateRange,omitempty" jsonschema:"Inclusive UTC dates in YYYY-MM-DD format on a date field."`
	DimensionFilters [][]struct {
		Field  string `json:"field"`
		Type   string `json:"type" jsonschema:"TEXT, NUMBER or BOOLEAN."`
		Values []any  `json:"values"`
	} `json:"dimensionFilters,omitempty" jsonschema:"AND across groups, OR within a group, matched against query output."`
}
type mcpWriteArgs struct {
	mcpDatabaseArgs
	Collection string           `json:"collection"`
	Pipeline   []map[string]any `json:"pipeline"`
}
type mcpDraftArgs struct {
	mcpWriteArgs
	Name string `json:"name"`
}
type mcpPublishArgs struct {
	mcpWriteArgs
	ID     string   `json:"id" jsonschema:"Permanent ID for a new published dataset."`
	Fields []string `json:"fields" jsonschema:"Names of the output fields to publish."`
}

func (s *Server) mcpServer(version string, permissions mcpPermissions) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "mongo-looker-gateway", Version: version}, &mcp.ServerOptions{
		Instructions: "Discover authorized sources, inspect their schemas and test read-only aggregation pipelines. Query results contain data from the selected source.",
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	registerMCPTool(server, "list_connections", "List accessible connection IDs, including @datasets when published data is granted.", mcpRead,
		func(w http.ResponseWriter, r *http.Request, _ struct{}) { s.listConnections(w, r) })
	registerMCPTool(server, "list_databases", "List permitted databases for a connection.", mcpRead,
		func(w http.ResponseWriter, r *http.Request, in mcpConnectionArgs) {
			if !reportConnectionID(in.ConnectionID) {
				invalidRequest(w)
				return
			}
			r.SetPathValue("id", in.ConnectionID)
			s.listDatabases(w, r)
		})
	registerMCPTool(server, "list_collections", "List permitted collections in a database, or datasets in @datasets/published.", mcpRead,
		func(w http.ResponseWriter, r *http.Request, in mcpDatabaseArgs) {
			r.URL.RawQuery = url.Values{"connectionId": {in.ConnectionID}, "database": {in.Database}}.Encode()
			s.listCollections(w, r)
		})
	registerMCPTool(server, "get_schema", "Inspect fields and types after an optional read-only pipeline, or the allowed fields of a published dataset.", mcpRead,
		func(w http.ResponseWriter, r *http.Request, _ mcpPipelineArgs) {
			r.Pattern = "POST /api/v1/schema"
			s.report(w, r)
		})
	registerMCPTool(server, "run_query", "Run a bounded read-only aggregation or query a published dataset. Select output fields. Results contain ordered fields and rows; limit interactive queries with a $limit stage.", mcpRead,
		func(w http.ResponseWriter, r *http.Request, _ mcpQueryArgs) {
			r.Pattern = "POST /api/v1/query"
			s.report(w, r)
		})
	registerMCPTool(server, "explain_query", "Explain a bounded read-only pipeline against a granted physical collection and return index and scan statistics.", mcpRead, s.explainMCPQuery)
	if permissions&mcpDraft != 0 {
		registerMCPTool(server, "save_query_draft", "Save a read-only pipeline on a granted physical source as a new query draft for human review.", mcpDraft,
			func(w http.ResponseWriter, r *http.Request, _ mcpDraftArgs) {
				s.audited("mcp.draft", s.createMCPDraft)(w, r)
			})
	}
	if permissions&mcpPublish != 0 {
		registerMCPTool(server, "publish_dataset", "Create a new published dataset from a granted physical source using a read-only pipeline and selected output fields.", mcpPublish,
			func(w http.ResponseWriter, r *http.Request, _ mcpPublishArgs) {
				s.audited("mcp.publish", s.publishMCPDataset)(w, r)
			})
	}
	return server
}

// Each tool calls a fixed gateway operation in-process under the scoped
// principal. The adapter exposes the same safe error messages as the HTTP API.
func registerMCPTool[I any](server *mcp.Server, name, description string, required mcpPermissions, handler func(http.ResponseWriter, *http.Request, I)) {
	no := false
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: required == mcpRead, DestructiveHint: &no, OpenWorldHint: &no,
	}}
	mcp.AddTool(server, tool, func(ctx context.Context, call *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		// The stateless tool lives for exactly one HTTP request, including with
		// older clients whose SDK session context detaches its cancellation.
		request, ok := ctx.Value(mcpRequestKey{}).(mcpRequest)
		if !ok {
			return nil, nil, errors.New("MCP request context is unavailable.")
		}
		r, err := http.NewRequestWithContext(request.ctx, http.MethodPost, "/mcp", bytes.NewReader(call.Params.Arguments))
		if err != nil {
			return nil, nil, err
		}
		token := reportToken(r)
		if token == nil || !token.MCP || toolPermissions(token)&required != required {
			return nil, nil, errors.New("MCP access is unavailable for this operation.")
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		w.Header().Set(diagnostic.RequestID, request.id)
		handler(w, r, in)
		data := bytes.TrimSpace(w.Body.Bytes())
		res := &mcp.CallToolResult{IsError: w.Code >= 400, Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
		if !res.IsError {
			res.StructuredContent = json.RawMessage(data)
		}
		return res, nil, nil
	})
}

func (s *Server) explainMCPQuery(w http.ResponseWriter, r *http.Request, _ mcpPipelineArgs) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		invalidRequest(w)
		return
	}
	req, err := parseReport(raw)
	if err != nil {
		invalidRequest(w)
		return
	}
	if req.connection == control.DatasetConnection {
		notConfigured(w)
		return
	}
	c, closeClient, err := s.resolve(r, req.connection, req.database, req.collection, req.pipeline)
	if err != nil {
		controlError(w, err)
		return
	}
	defer closeClient()
	ctx, cancel := c.operationContext(r.Context(), req.database)
	defer cancel()
	stats, err := engine.Explain(ctx, c.database(req.database).Collection(req.collection), req.pipeline, c.endpoint(req.database).readPreference)
	if err != nil {
		operationError(w, ctx, err)
		return
	}
	reply(w, http.StatusOK, stats)
}
