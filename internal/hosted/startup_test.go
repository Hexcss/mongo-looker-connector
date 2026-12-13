package hosted

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type probeBody struct {
	*strings.Reader
	closed bool
}

func (b *probeBody) Close() error {
	b.closed = true
	return nil
}

func TestCheckGatewayUsesServiceIdentityAndRequiresHealthyGateway(t *testing.T) {
	const healthy = `{"status":"ok"}`
	for _, tc := range []struct {
		name string
		code int
		body string
		want codes.Code
	}{
		{"healthy", 200, healthy, codes.OK},
		{"access pending", 403, "private", codes.PermissionDenied},
		{"unauthenticated", 401, healthy, codes.Unauthenticated},
		{"redirect", 302, healthy, codes.DataLoss},
		{"overloaded", 429, healthy, codes.ResourceExhausted},
		{"unavailable", 503, healthy, codes.Unavailable},
		{"invalid status", 200, `{"status":"unhealthy"}`, codes.DataLoss},
		{"trailing data", 200, healthy + "private", codes.DataLoss},
		{"large body", 200, healthy + strings.Repeat(" ", 65536), codes.DataLoss},
		{"transport failure", 0, "", codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &probeBody{Reader: strings.NewReader(tc.body)}
			calls := 0
			transport := probeTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.String() != "https://private.run.app/health" || r.Header.Get("Authorization") != "Bearer private" {
					t.Fatal("expected an authenticated gateway health check")
				}
				if d, ok := r.Context().Deadline(); !ok || time.Until(d) > 5*time.Second {
					t.Fatal("unbounded health request")
				}
				if tc.code == 0 {
					return nil, errors.New("private credentials")
				}
				return &http.Response{StatusCode: tc.code, Header: http.Header{"Location": {"https://private.invalid"}}, Body: body}, nil
			})
			p := &proxy{gateway: "https://private.run.app", client: &http.Client{
				Transport:     &oauth2.Transport{Base: transport, Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "private"})},
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			}}
			err := p.CheckGateway(t.Context())
			if status.Code(err) != tc.want || err != nil && strings.Contains(err.Error(), "private") {
				t.Fatal("unexpected health result or leaked upstream details")
			}
			if calls != 1 || tc.code != 0 && !body.closed || len(tc.body)-body.Len() > 1024 {
				t.Fatal("expected one bounded request with response body closed")
			}
		})
	}
}

func TestCheckGatewayHonorsCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := &proxy{gateway: "https://private.run.app", client: &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Context().Err() == nil {
			t.Fatal("caller cancellation ignored")
		}
		return nil, r.Context().Err()
	})}}
	if err := p.CheckGateway(ctx); status.Code(err) != codes.Canceled {
		t.Fatal("expected a canceled probe")
	}
}
