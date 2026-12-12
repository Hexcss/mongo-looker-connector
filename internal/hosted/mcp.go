package hosted

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
)

var mcpBearer = regexp.MustCompile(`(?i:^Bearer )(?P<key>mlcmcp_[0-9a-f]{32}\.[A-Za-z0-9_-]{43})$`)

// The hosted service supplies Cloud Run's transport identity. The private
// gateway independently verifies the agent credential on every MCP request.
func (p *proxy) serveMCP(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != "/mcp" {
		proxyError(w, "Use the MCP endpoint without query parameters.", 400)
		return
	}
	if len(r.Header.Values("Origin")) > 1 || r.Header.Get("Origin") != "" && !p.sameOrigin(r) {
		proxyError(w, "The request origin is not allowed.", 403)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token := mcpBearer.FindStringSubmatch(r.Header.Get("Authorization"))
	if len(r.Header.Values("Authorization")) != 1 || len(token) != 2 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp"`)
		proxyError(w, "Supply the MCP credential issued by the workspace owner.", 401)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		proxyError(w, "Use application/json.", 415)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		proxyError(w, "Request too large.", 413)
		return
	}
	up, err := http.NewRequestWithContext(r.Context(), http.MethodPost, p.gateway+"/mcp", bytes.NewReader(body))
	if err != nil {
		proxyError(w, "Invalid MCP request.", 400)
		return
	}
	up.Header.Set("X-MLC-MCP-Token", token[1])
	up.Header.Set("Content-Type", "application/json")
	for _, h := range []string{"Accept", "MCP-Protocol-Version", "Mcp-Method", "Mcp-Name"} {
		for _, v := range r.Header.Values(h) {
			up.Header.Add(h, v)
		}
	}
	finish := p.mcpBudget.Begin(p.clientAddress(r), 2*time.Second, 8, 8)
	if finish == nil {
		w.Header().Set("Retry-After", "2")
		proxyError(w, "Too many MCP authentication attempts. Try again shortly.", http.StatusTooManyRequests)
		return
	}
	res, err := p.client.Do(up)
	// A disabled gateway still uses its catalog to check the MCP setting.
	finish(err == nil && res.Header.Get("X-MLC-MCP-Authorized") != "true" &&
		(res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusNotFound))
	if err != nil {
		proxyError(w, "The MCP gateway is unavailable.", 502)
		return
	}
	defer res.Body.Close()
	diagnostic.AdoptUpstreamID(w, res.Header)
	if res.StatusCode < 300 && res.Header.Get("X-MLC-MCP-Authorized") != "true" || res.StatusCode >= 300 && res.StatusCode < 400 {
		proxyError(w, "Unexpected MCP gateway response.", 502)
		return
	}
	if res.StatusCode == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "2")
	}
	if res.StatusCode == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp"`)
	}
	if ct := res.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/json") {
		w.Header().Set("Content-Type", "application/json")
	} else if res.StatusCode == 200 {
		proxyError(w, "Unexpected MCP gateway response format.", 502)
		return
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}
