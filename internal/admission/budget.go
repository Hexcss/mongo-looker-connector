// Package admission bounds authentication work per identity and per instance.
package admission

import (
	"sync"
	"time"
)

const maxKeys = 4096

type bucket struct {
	pending  int
	refilled time.Time // time at which all charged attempts have refilled
}

// Budget keeps only active identities. A distinct Budget is used for each
// policy. Its zero value is ready to use.
type Budget struct {
	mu        sync.Mutex
	keys      map[string]*bucket
	nextSweep time.Time
}

// Begin reserves an attempt, including while its authentication is in flight.
// A nil result means busy. Call the returned function exactly once, passing
// true to charge the attempt or false to release only its reservation.
func (b *Budget) Begin(key string, interval time.Duration, burst, concurrent int) func(bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.keys == nil {
		b.keys = make(map[string]*bucket)
	}
	if !now.Before(b.nextSweep) {
		for k, entry := range b.keys {
			if entry.pending == 0 && !entry.refilled.After(now) {
				delete(b.keys, k)
			}
		}
		b.nextSweep = now.Add(interval)
	}
	entry := b.keys[key]
	if entry == nil {
		if len(b.keys) >= maxKeys {
			return nil
		}
		entry = &bucket{}
		b.keys[key] = entry
	}
	// The outstanding refill time is the charged portion of the burst.
	// Reserve room for every pending attempt until its outcome is known.
	if entry.pending >= concurrent || entry.refilled.After(now.Add(time.Duration(burst-entry.pending-1)*interval)) {
		return nil
	}
	entry.pending++
	return func(charge bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		now := time.Now()
		entry.pending--
		if charge {
			if entry.refilled.Before(now) {
				entry.refilled = now
			}
			entry.refilled = entry.refilled.Add(interval)
		}
		if entry.pending == 0 && !entry.refilled.After(now) {
			delete(b.keys, key)
		}
	}
}
