package hosted

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestClientAdmissionIsolatedAtPublicIngress(t *testing.T) {
	for _, path := range []string{"/session/login", "/mcp"} {
		t.Run(path, func(t *testing.T) {
			calls := 0
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(401)
			}))
			defer up.Close()
			p := &proxy{gateway: up.URL, client: up.Client()}
			request := func(client string, index int) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
				r.RemoteAddr = client
				r.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", index+1))
				r.Header.Set("Origin", "https://example.com")
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer mlcmcp_"+strings.Repeat("a", 32)+"."+strings.Repeat("x", 43))
				w := httptest.NewRecorder()
				p.ServeHTTP(w, r)
				return w
			}
			for i := range 8 {
				if got := request("192.0.2.1:1234", i).Code; got != 401 {
					t.Fatalf("attempt %d: got %d", i, got)
				}
			}
			if got := request("192.0.2.1:4567", 9); got.Code != 429 || got.Header().Get("Retry-After") == "" || calls != 8 {
				t.Fatalf("exhausted client: HTTP %d after %d upstream calls", got.Code, calls)
			}
			if got := request("192.0.2.2:1234", 10).Code; got != 401 || calls != 9 {
				t.Fatalf("other client: HTTP %d after %d upstream calls", got, calls)
			}
		})
	}
}

func TestClientIdentityFromConfiguredIngress(t *testing.T) {
	for _, tc := range []struct {
		name, trustedProxy, from, want string
		managed                        bool
	}{
		{"direct", "", "192.0.2.9:80", "192.0.2.9", false},
		{"managed", "", "127.0.0.1:80", "192.0.2.40", true},
		{"IPv6 network", "", "[2001:db8:aa:bb::9]:80", "2001:db8:aa:bb::/64", false},
		{"mapped IPv4", "", "[::ffff:192.0.2.9]:80", "192.0.2.9", false},
		{"trusted standalone proxy", "192.0.2.9", "192.0.2.9:80", "192.0.2.40", false},
		{"other standalone peer", "192.0.2.9", "192.0.2.10:80", "192.0.2.10", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &proxy{cloudRunIngress: tc.managed}
			if tc.trustedProxy != "" {
				p.trustedProxy = netip.MustParseAddr(tc.trustedProxy)
			}
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.from
			r.Header.Add("X-Forwarded-For", "192.0.2.99")
			r.Header.Add("X-Forwarded-For", "192.0.2.72, 192.0.2.40")
			if got := p.clientAddress(r); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
