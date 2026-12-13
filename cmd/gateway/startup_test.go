package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCatalogStartupWaitsForStableAccessAfterProvisioning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var attempts int
		err := waitForAccess(t.Context(), "catalog", func(ctx context.Context) error {
			attempts++
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 5*time.Second {
				t.Fatal("unbounded startup attempt")
			}
			switch attempts {
			case 1:
				<-ctx.Done()
				return ctx.Err()
			case 2, 7:
				return status.Error(codes.PermissionDenied, "waiting for access")
			default:
				return nil
			}
		})
		if err != nil || attempts != 14 || time.Since(start) < 58*time.Second {
			t.Fatalf("unstable catalog accepted after %d attempts in %v: %v", attempts, time.Since(start), err)
		}
	})
}

func TestCatalogStartupFastPathAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		err := waitForAccess(t.Context(), "catalog", func(context.Context) error {
			calls++
			return nil
		})
		if err != nil || calls != 1 || time.Since(start) != 0 {
			t.Fatal("healthy cold start was delayed", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		err = waitForAccess(ctx, "catalog", func(context.Context) error {
			return errors.New("unavailable")
		})
		if !errors.Is(err, context.Canceled) || time.Since(start) != 100*time.Millisecond {
			t.Fatal("startup did not stop during backoff", err)
		}
	})
}

func TestCatalogStartupFailsClosedAndRedactsErrors(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		attempts := 0
		err := waitForAccess(t.Context(), "catalog", func(context.Context) error {
			attempts++
			return status.Error(codes.PermissionDenied, "confidential")
		})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 210*time.Second || attempts > 32 {
			t.Fatalf("unexpected startup result after %d attempts in %v: %v", attempts, time.Since(start), err)
		}
		if !strings.Contains(logs.String(), "PermissionDenied") || strings.Contains(logs.String()+err.Error(), "confidential") {
			t.Fatal("missing or unsafe diagnostics")
		}
	})
}

func TestRehearsalOutageOnlyInDisposableSandbox(t *testing.T) {
	const (
		project  = "mongo-looker-connector"
		database = "mlc-rehearsal-unavailable"
		secret   = "mlc-rehearsal-secrets"
		service  = "mlc-rehearsal-gateway"
	)
	for _, tc := range []struct {
		flag, service, project, database, secret string
		wantOutage, wantError                    bool
	}{
		{"", "gateway", "production", "catalog", "secret", false, false},
		{"false", service, project, database, secret, false, false},
		{"true", service, project, database, secret, true, false},
		{"1", service, project, database, secret, false, true},
		{"true", "gateway", project, database, secret, false, true},
		{"true", service, "production", database, secret, false, true},
		{"true", service, project, "mlc-rehearsal", secret, false, true},
		{"true", service, project, database, "other-secret", false, true},
	} {
		t.Setenv("MLC_REHEARSAL_CATALOG_OUTAGE", tc.flag)
		t.Setenv("K_SERVICE", tc.service)
		outage, err := rehearsalCatalogOutage(tc.project, tc.database, tc.secret)
		if outage != tc.wantOutage || (err != nil) != tc.wantError {
			t.Errorf("unexpected result for %+v: %v, %v", tc, outage, err)
		}
	}
}
