package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const (
	maxManagedClients = 16
	managedIdleTime   = 2 * time.Minute
)

// Each entry owns one driver (including its socket pools), never a grant or
// allowlist. Removing an entry prevents new leases. The final reader closes it.
type managedClients struct {
	mu      sync.Mutex
	entries map[string]*managedClient
	closed  bool
}

type managedClient struct {
	id, generation, revision string
	credential               [sha256.Size]byte
	refs                     int
	idleSince                time.Time
	timer                    *time.Timer

	// Written once by the first reader, published by closing ready.
	ready chan struct{}
	conn  connection
	err   error
}

func (s *Server) openManaged(ctx context.Context, meta control.Connection, visible map[string][]string) (connection, func(), error) {
	// Consult the catalog even on warm hits. A disabled secret or a failed
	// credential lookup must never fall back to an authenticated socket.
	uri, err := s.admin.store.URI(ctx, meta)
	if err != nil {
		s.managed.invalidate(meta.ID, meta.Revision)
		return connection{}, nil, err
	}
	e, fresh, retired := s.managed.reserve(meta, sha256.Sum256([]byte(uri)))
	if e == nil {
		return connection{}, nil, mongo.ErrClientDisconnected
	}
	retired.disconnect()
	release := sync.OnceFunc(func() { s.managed.release(e) })
	if fresh {
		// URI parsing may perform SRV lookups. Keep unrelated sources and
		// cancellation of waiting readers independent of that work.
		e.conn, e.err = openConnection(uri, nil, &s.pools.Managed)
		close(e.ready)
	} else {
		select {
		case <-e.ready:
		case <-ctx.Done():
			release()
			return connection{}, nil, ctx.Err()
		}
	}
	if e.err != nil {
		// Let retries start immediately even while other waiters unwind.
		s.managed.mu.Lock()
		if s.managed.entries[e.id] == e {
			delete(s.managed.entries, e.id)
		}
		s.managed.mu.Unlock()
		release()
		return connection{}, nil, e.err
	}
	if err := ctx.Err(); err != nil {
		release()
		return connection{}, nil, err
	}
	c := e.conn
	c.credential = e.credential
	c.databases = visible
	return c, release, nil
}

// reserve returns a lease, whether this caller must initialize the driver,
// and any idle client to disconnect outside the lock.
func (p *managedClients) reserve(meta control.Connection, credential [sha256.Size]byte) (e *managedClient, fresh bool, retired *managedClient) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, false, nil
	}
	if old := p.entries[meta.ID]; old != nil {
		if old.generation == meta.Generation && old.revision == meta.Revision && old.credential == credential &&
			(old.refs > 0 || time.Since(old.idleSince) < managedIdleTime) {
			if old.timer != nil {
				old.timer.Stop()
				old.timer = nil
			}
			old.refs++
			return old, false, nil
		}
		retired = p.remove(old)
	}
	if len(p.entries) == maxManagedClients {
		var oldest *managedClient
		for _, candidate := range p.entries {
			if candidate.refs == 0 && (oldest == nil || candidate.idleSince.Before(oldest.idleSince)) {
				oldest = candidate
			}
		}
		if oldest != nil {
			retired = p.remove(oldest)
		}
	}
	e = &managedClient{id: meta.ID, generation: meta.Generation, revision: meta.Revision,
		credential: credential, refs: 1, ready: make(chan struct{})}
	if p.entries == nil {
		p.entries = make(map[string]*managedClient)
	}
	// All slots busy with other sources? Keep this request's driver private
	// and close it on release, as for an already retired client.
	if len(p.entries) < maxManagedClients {
		p.entries[meta.ID] = e
	}
	return e, true, retired
}

func (p *managedClients) release(e *managedClient) {
	p.mu.Lock()
	e.refs--
	if e.refs != 0 {
		p.mu.Unlock()
		return
	}
	if p.entries[e.id] != e {
		p.mu.Unlock()
		e.disconnect()
		return
	}
	since := time.Now()
	e.idleSince = since
	e.timer = time.AfterFunc(managedIdleTime, func() { p.expire(e, since) })
	p.mu.Unlock()
}

func (p *managedClients) expire(e *managedClient, since time.Time) {
	p.mu.Lock()
	// A stopped timer may already be running after a newer lease.
	if p.entries[e.id] != e || e.refs != 0 || e.idleSince != since {
		p.mu.Unlock()
		return
	}
	p.remove(e)
	p.mu.Unlock()
	e.disconnect()
}

func (p *managedClients) invalidate(id, revision string) {
	p.mu.Lock()
	var retired *managedClient
	if e := p.entries[id]; e != nil && e.revision == revision {
		retired = p.remove(e)
	}
	p.mu.Unlock()
	retired.disconnect()
}

// Caller holds mu. Only an idle client can be closed immediately.
func (p *managedClients) remove(e *managedClient) *managedClient {
	delete(p.entries, e.id)
	if e.refs != 0 {
		return nil
	}
	e.timer.Stop()
	return e
}

func (e *managedClient) disconnect() {
	if e == nil || e.conn.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = e.conn.client.Disconnect(ctx)
}

func (p *managedClients) close(ctx context.Context) error {
	p.mu.Lock()
	p.closed = true
	var idle []*managedClient
	for _, e := range p.entries {
		if retired := p.remove(e); retired != nil {
			idle = append(idle, retired)
		}
	}
	p.mu.Unlock()
	var err error
	for _, e := range idle {
		err = errors.Join(err, e.conn.client.Disconnect(ctx))
	}
	return err
}
