package diagnostic

import (
	"log/slog"
	"sync"

	"go.mongodb.org/mongo-driver/v2/event"
)

// SourcePools covers only reporting clients in this gateway process. Keep
// revision-scoped managed clients separate from long-lived static pools.
type SourcePools struct {
	Static, Managed SourcePool
}

// SourcePool aggregates driver events across endpoints without retaining
// addresses, connection IDs, namespaces, failure details or credentials.
type SourcePool struct {
	mu                         sync.Mutex
	created, ready, open, peak int64
}

func (p *SourcePool) Monitor() *event.PoolMonitor {
	return &event.PoolMonitor{Event: func(e *event.PoolEvent) {
		switch e.Type {
		case event.ConnectionCreated:
			p.mu.Lock()
			p.created++
			p.open++
			p.peak = max(p.open, p.peak)
			p.mu.Unlock()
		case event.ConnectionReady:
			p.mu.Lock()
			p.ready++
			p.mu.Unlock()
		case event.ConnectionClosed:
			p.mu.Lock()
			p.open--
			p.mu.Unlock()
		}
	}}
}

func (p *SourcePool) stats(name string) slog.Attr {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slog.Group(name, slog.Int64("created", p.created), slog.Int64("ready", p.ready),
		slog.Int64("open", p.open), slog.Int64("peak", p.peak))
}
