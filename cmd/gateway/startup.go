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
func waitForCatalog(parent context.Context, check func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, 210*time.Second)
	defer cancel()
	delay := time.Second
	confirm := false
	for attempt := 1; ctx.Err() == nil; attempt++ {
		probe, stop := context.WithTimeout(ctx, 5*time.Second)
		err := check(probe)
		if err == nil {
			err = probe.Err()
		}
		stop()
		if err == nil {
			// A normal cold start needs one probe. After an access failure,
			// confirm recovery once more while IAM changes propagate.
			if attempt == 1 || confirm {
				return ctx.Err()
			}
			confirm = true
			delay = time.Second
		} else {
			confirm = false
			slog.Warn("catalog startup pending", "attempt", attempt, "code", status.Code(err).String())
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
			delay = min(2*delay, 8*time.Second)
		}
	}
	return fmt.Errorf("administration catalog failed startup checks: %w", ctx.Err())
}
