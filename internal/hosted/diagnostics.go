package hosted

import (
	"net/http"
	"strings"

	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
)

func routeTemplate(path string) string {
	switch path {
	case "/", "/mcp", "/session/login", "/session/logout", "/session/redeem",
		"/api/v1/admin/datasets/validate", "/api/v1/connections", "/api/v1/collections", "/api/v1/query", "/api/v1/schema":
		return path
	case "/admin/", "/admin/console.js", "/admin/console.css", "/admin/mark.svg", "/admin/inter.woff2", "/login.css", "/login.js":
		return "console_asset"
	}
	if reportingDatabasePath.MatchString(path) {
		return "/api/v1/connections/{id}/databases"
	}
	if !privatePath.MatchString(path) {
		return "unmatched"
	}
	// The ingress allowlist fixes the resource, workspace operation and suffix.
	// Replace every variable resource identifier before using the path in logs.
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/admin/"), "/")
	if len(parts) > 1 {
		if parts[0] == "workspace" || parts[0] == "mcp" {
			if len(parts) == 3 {
				parts[2] = "{id}"
			}
		} else {
			parts[1] = "{id}"
		}
	}
	return "/api/v1/admin/" + strings.Join(parts, "/")
}

func proxyError(w http.ResponseWriter, message string, status int) {
	code := "invalid_request"
	switch status {
	case 401:
		code = "unauthorized"
	case 403:
		code = "forbidden"
	case 413:
		code = "limit_exceeded"
	case 415:
		code = "unsupported_media_type"
	case 429:
		code = "rate_limited"
	case 502:
		code = "upstream_error"
	}
	diagnostic.Fail(w, status, code, message, "", 0)
}
