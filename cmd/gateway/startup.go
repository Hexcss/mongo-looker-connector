package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"google.golang.org/grpc/status"
)

// The outage drill needs a live listener with a failing /ready. Never allow
// the exception to apply to the real catalog, even in the sandbox.
func rehearsalCatalogOutage(project, database, secret string) (bool, error) {
	switch os.Getenv("MLC_REHEARSAL_CATALOG_OUTAGE") {
	case "", "false":
		return false, nil
	case "true":
		if os.Getenv("K_SERVICE") == "mlc-rehearsal-gateway" && project == "mongo-looker-connector" &&
			database == "mlc-rehearsal-unavailable" && secret == "mlc-rehearsal-secrets" {
			return true, nil
		}
	}
	return false, errors.New("invalid MLC_REHEARSAL_CATALOG_OUTAGE configuration")
}

// Only retry the synthetic check, never a request or an audit write. Leave
// headroom under Cloud Run's four-minute startup limit for process startup.
func waitForAccess(parent context.Context, dependency string, check func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, 210*time.Second)
	defer cancel()
	delay := time.Second
	successes := 0
	for attempt := 1; ctx.Err() == nil; attempt++ {
		probe, stop := context.WithTimeout(ctx, 5*time.Second)
		err := check(probe)
		if err == nil {
			err = probe.Err()
		}
		stop()
		pause := delay
		if err == nil {
			// A single healthy cold-start probe is enough on established grants.
			// New grants can alternate between allowed and denied for minutes.
			// After any failure, require seven successes spanning at least 30s.
			successes++
			if attempt == 1 || successes == 7 {
				return ctx.Err()
			}
			pause = 5 * time.Second
			delay = time.Second
		} else {
			successes = 0
			delay = min(2*delay, 8*time.Second)
			slog.Warn("startup pending", "dependency", dependency, "attempt", attempt, "code", status.Code(err).String())
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
	return fmt.Errorf("%s failed startup checks: %w", dependency, ctx.Err())
}
