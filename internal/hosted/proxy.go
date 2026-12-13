// Package hosted serves the browser-facing console. This service's identity can
// invoke the private gateway. Only the gateway authorizes the browser session.
package hosted

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/admission"
	"github.com/Hexcss/mongo-looker-connector/internal/console"
	"github.com/Hexcss/mongo-looker-connector/internal/diagnostic"
	"golang.org/x/oauth2"
	"google.golang.org/api/idtoken"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const cookieName = "__Host-mlc-session"
const maxBody = 256 << 10

var key = regexp.MustCompile("^[a-zA-Z0-9_-]{43}$")
var privatePath = regexp.MustCompile(`^/api/v1/admin/(readiness|audit|connections/[A-Za-z0-9_-]{1,64}/test|impact|tokens/[a-f0-9]{32}/rotate|mcp(/tokens(/[a-f0-9]{32})?)?|(connections|datasets|tokens)(/[A-Za-z0-9_-]{1,64})?|users(/[a-f0-9]{64}(/reset-password)?)?|preview|me|password|bootstrap-owner|workspace/(open|preview|explain|drafts(/[0-9a-f]{64})?|looker/[A-Za-z0-9_-]{1,64}))$`)

//go:embed login.html
var landing string

//go:embed login.js
var script string

//go:embed login.css
var style string

type proxy struct {
	mode                   string
	gateway                string
	client                 *http.Client
	assets                 http.Handler
	standalone             bool
	cloudRunIngress        bool
	trustedProxy           netip.Addr
	loginBudget, mcpBudget admission.Budget
}

// The private Cloud Run rehearsal still uses a combined proxy. Standalone
// installations always select a single surface, including in the demo.
func hostedMode() (string, error) {
	switch mode := os.Getenv("MLC_HOSTED_MODE"); mode {
	case "", "admin", "reporting":
		return mode, nil
	default:
		return "", errors.New("MLC_HOSTED_MODE must be admin or reporting")
	}
}

func Open(ctx context.Context, upstream string) (*proxy, error) {
	mode, err := hostedMode()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "https" || u.Host != u.Hostname() || !strings.HasSuffix(u.Hostname(), ".run.app") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("MLC_HOSTED_GATEWAY must be a Cloud Run HTTPS origin")
	}
	source, err := idtoken.NewTokenSource(ctx, upstream)
	if err != nil {
		return nil, errors.New("could not initialize hosted service identity")
	}
	client := &http.Client{
		Transport: &oauth2.Transport{Source: source}, Timeout: 25 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &proxy{mode: mode, gateway: upstream, client: client, assets: http.StripPrefix("/admin", console.Handler()), cloudRunIngress: os.Getenv("K_SERVICE") != ""}, nil
}

// CheckGateway verifies the proxy's Cloud Run invoker grant before listening.
// Check liveness so an intentional catalog outage can still reach /ready.
func (p *proxy) CheckGateway(ctx context.Context) error {
	const healthy = `{"status":"ok"}`
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.gateway+"/health", nil)
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid gateway origin")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		return status.Error(codes.Unavailable, "gateway unreachable")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(healthy)+1)))
		if err == nil && string(body) == healthy {
			return nil
		}
	case http.StatusUnauthorized:
		return status.Error(codes.Unauthenticated, "gateway authentication failed")
	case http.StatusForbidden:
		return status.Error(codes.PermissionDenied, "gateway invocation denied")
	case http.StatusTooManyRequests:
		return status.Error(codes.ResourceExhausted, "gateway busy")
	default:
		if resp.StatusCode >= 500 {
			return status.Error(codes.Unavailable, "gateway unavailable")
		}
	}
	return status.Error(codes.DataLoss, "unexpected gateway health response")
}

// OpenStandalone uses only the upstream selected at service startup. The
// gateway's administrative routes still require a session or operator proof.
func OpenStandalone(upstream string) (http.Handler, error) {
	mode, err := hostedMode()
	if err != nil {
		return nil, err
	}
	if mode == "" {
		return nil, errors.New("standalone requires MLC_HOSTED_MODE=admin or reporting")
	}
	u, err := url.Parse(upstream)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.Path != "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("MLC_STANDALONE_UPSTREAM must be an HTTP(S) origin")
	}
	client := &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	p := &proxy{mode: mode, gateway: upstream, client: client, assets: http.StripPrefix("/admin", console.Handler()), standalone: true}
	if value := os.Getenv("MLC_TRUSTED_PROXY_IP"); value != "" {
		addr, err := netip.ParseAddr(value)
		if err != nil || addr.Zone() != "" {
			return nil, errors.New("MLC_TRUSTED_PROXY_IP must identify one reverse proxy IP address")
		}
		p.trustedProxy = addr.Unmap()
	}
	return p, nil
}

func localHost(hostPort string) bool {
	host := (&url.URL{Host: hostPort}).Hostname()
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (p *proxy) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if fetchSite := r.Header.Get("Sec-Fetch-Site"); fetchSite != "" && fetchSite != "same-origin" {
		return false
	}
	if origin == "https://"+r.Host {
		return true
	}
	return p.standalone && localHost(r.Host) && origin == "http://"+r.Host
}

func (p *proxy) upstream(r *http.Request, method, path, authKey, secret string, body io.Reader) (*http.Response, error) {
	target, err := http.NewRequestWithContext(r.Context(), method, p.gateway+path, body)
	if err != nil {
		return nil, err
	}
	if authKey != "" {
		target.Header.Set(authKey, secret)
	}
	target.Header.Set("X-MLC-Request", "console")
	if body != nil {
		target.Header.Set("Content-Type", "application/json")
	}
	return p.client.Do(target)
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	diagnostic.Serve(w, r, "console", routeTemplate(r.URL.Path), nil, p.serve)
}

func (p *proxy) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	// Refuse a legacy reverse proxy forwarding the original public Host to
	// the admin listener. The access boundary is the loopback binding.
	if p.standalone && p.mode == "admin" && !localHost(r.Host) {
		http.NotFound(w, r)
		return
	}
	if p.mode != "admin" {
		if r.URL.Path == "/mcp" {
			p.serveMCP(w, r)
			return
		}
		if p.reporting(w, r) {
			return
		}
	}
	adminOnly := p.mode == "admin" && (r.URL.Path == "/mcp" ||
		strings.HasPrefix(r.URL.Path, "/api/v1/") && !privatePath.MatchString(r.URL.Path))
	if p.mode == "reporting" || adminOnly || r.URL.RawQuery != "" || r.URL.EscapedPath() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	if r.Method != "GET" && !p.sameOrigin(r) {
		proxyError(w, "Use the hosted console to send this request.", 403)
		return
	}
	cookie, err := r.Cookie(cookieName)
	signed := err == nil && key.MatchString(cookie.Value)
	switch {
	case r.Method == "GET" && r.URL.Path == "/":
		h.Set("Content-Type", "text/html; charset=utf-8")
		page := landing
		if p.standalone || p.mode == "admin" {
			page = strings.Replace(page, `id="operator"`, `id="operator" hidden`, 1)
		}
		if signed {
			page = strings.Replace(page, `id="session" hidden`, `id="session"`, 1)
		}
		io.WriteString(w, page)
	case r.Method == "GET" && r.URL.Path == "/login.js":
		h.Set("Content-Type", "text/javascript")
		io.WriteString(w, script)
	case r.Method == "GET" && r.URL.Path == "/login.css":
		h.Set("Content-Type", "text/css")
		io.WriteString(w, style)
	case r.Method == "GET" && (r.URL.Path == "/admin/mark.svg" || r.URL.Path == "/admin/inter.woff2"):
		// Sign-in shares only these assets with the authenticated workspace.
		p.assets.ServeHTTP(w, r)
	case r.Method == "POST" && r.URL.Path == "/session/redeem":
		p.redeem(w, r)
	case r.Method == "POST" && r.URL.Path == "/session/login":
		p.login(w, r)
	case !signed:
		if r.Method == "GET" && r.URL.Path == "/admin/" {
			http.Redirect(w, r, "/", 303)
			return
		}
		proxyError(w, "Sign in to the hosted console.", 401)
	case r.Method == "POST" && r.URL.Path == "/session/logout":
		resp, err := p.upstream(r, "POST", "/api/v1/admin/end-session", "X-MLC-Hosted-Session", cookie.Value, nil)
		if err != nil {
			proxyError(w, "The gateway is unavailable.", 502)
			return
		}
		defer resp.Body.Close()
		diagnostic.AdoptUpstreamID(w, resp.Header)
		if resp.StatusCode != 204 && resp.StatusCode != 401 {
			proxyError(w, "Sign out failed. Try again.", 502)
			return
		}
		http.SetCookie(w, sessionCookie("", -1))
		http.Redirect(w, r, "/", 303)
	case r.Method == "GET" && (r.URL.Path == "/admin/" || r.URL.Path == "/admin/console.js" || r.URL.Path == "/admin/console.css"):
		p.assets.ServeHTTP(w, r)
	case privatePath.MatchString(r.URL.Path):
		p.api(w, r, cookie.Value)
	default:
		http.NotFound(w, r)
	}
}

func sessionCookie(value string, seconds int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: seconds}
}

func (p *proxy) redeem(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
	if err != nil || !key.Match(raw) {
		proxyError(w, "Invalid login link.", 400)
		return
	}
	p.startSession(w, r, "/api/v1/hosted/exchange", "X-MLC-Login-Ticket", string(raw), nil)
}

func (p *proxy) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/json" {
		proxyError(w, "Use the console sign-in form.", 415)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		proxyError(w, "Request too large.", 413)
		return
	}
	finish := p.loginBudget.Begin(p.clientAddress(r), 2*time.Second, 8, 2)
	if finish == nil {
		w.Header().Set("Retry-After", "2")
		proxyError(w, "Too many sign-in attempts.", http.StatusTooManyRequests)
		return
	}
	rejected := false
	defer func() { finish(rejected) }()
	rejected = p.startSession(w, r, "/api/v1/hosted/login", "", "", bytes.NewReader(raw))
}

// startSession reports whether the gateway rejected the submitted credentials or login body.
func (p *proxy) startSession(w http.ResponseWriter, r *http.Request, path, authHeader, secret string, body io.Reader) bool {
	resp, err := p.upstream(r, "POST", path, authHeader, secret, body)
	if err != nil {
		proxyError(w, "The gateway is unavailable.", 502)
		return false
	}
	defer resp.Body.Close()
	diagnostic.AdoptUpstreamID(w, resp.Header)
	if resp.StatusCode != 200 {
		if resp.StatusCode == 429 {
			w.Header().Set("Retry-After", "10")
			proxyError(w, "Too many sign-in attempts.", 429)
		} else if resp.StatusCode == 401 {
			proxyError(w, "Sign-in credentials expired or incorrect.", 401)
		} else {
			proxyError(w, "The gateway could not complete sign-in.", 502)
		}
		return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusBadRequest
	}
	var result struct {
		Session   string
		ExpiresAt time.Time
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&result) != nil || !key.MatchString(result.Session) {
		proxyError(w, "Invalid gateway response.", 502)
		return false
	}
	remaining := int(time.Until(result.ExpiresAt).Seconds())
	if remaining < 1 {
		proxyError(w, "Session expired.", 401)
		return false
	}
	http.SetCookie(w, sessionCookie(result.Session, min(3600, remaining)))
	w.WriteHeader(204)
	return false
}

func (p *proxy) api(w http.ResponseWriter, r *http.Request, session string) {
	var body io.Reader
	switch r.Method {
	case "GET":
	case "POST", "PUT", "DELETE":
		if r.Header.Get("X-MLC-Request") != "console" || r.Header.Get("Content-Type") != "application/json" {
			proxyError(w, "Use the console to send this request.", 403)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			proxyError(w, "Request too large.", 413)
			return
		}
		body = strings.NewReader(string(b))
	default:
		w.WriteHeader(405)
		return
	}
	resp, err := p.upstream(r, r.Method, r.URL.Path, "X-MLC-Hosted-Session", session, body)
	if err != nil {
		proxyError(w, "The gateway is unavailable.", 502)
		return
	}
	defer resp.Body.Close()
	diagnostic.AdoptUpstreamID(w, resp.Header)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		proxyError(w, "Unexpected gateway redirect.", 502)
		return
	}
	if resp.StatusCode == 401 || r.URL.Path == "/api/v1/admin/password" && resp.StatusCode == 204 {
		http.SetCookie(w, sessionCookie("", -1))
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
