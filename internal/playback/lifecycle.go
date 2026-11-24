package playback

import (
	"context"
	"sync"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

type lifecycleCallback struct {
	mu     sync.RWMutex
	active bool
	closed bool
	call   func(string)
}
type lifecycleChange struct {
	id     string
	closed bool
}
type lifecycleKey struct{}
type lifecycleBatch struct{ changes []lifecycleChange }

// Registrars detach and drain callbacks. Callbacks run after durability and
// after the public mutation has released all topology and session locks.
func (c *Core) OnSessionClosed(fn func(string)) func() { return c.onLifecycle(true, fn) }
func (c *Core) OnSourceChanged(fn func(string)) func() { return c.onLifecycle(false, fn) }
func (c *Core) onLifecycle(closed bool, fn func(string)) func() {
	entry := &lifecycleCallback{active: true, closed: closed, call: fn}
	c.lifecycleMu.Lock()
	if c.lifecycle == nil {
		c.lifecycle = map[*lifecycleCallback]struct{}{}
	}
	c.lifecycle[entry] = struct{}{}
	c.lifecycleMu.Unlock()
	return func() {
		c.lifecycleMu.Lock()
		delete(c.lifecycle, entry)
		c.lifecycleMu.Unlock()
		entry.mu.Lock()
		entry.active = false
		entry.mu.Unlock()
	}
}
func (c *Core) lifecycleScope(ctx context.Context) (context.Context, func()) {
	if _, ok := ctx.Value(lifecycleKey{}).(*lifecycleBatch); ok {
		return ctx, func() {}
	}
	batch := &lifecycleBatch{}
	return context.WithValue(ctx, lifecycleKey{}, batch), func() {
		for _, change := range batch.changes {
			c.lifecycleMu.Lock()
			entries := make([]*lifecycleCallback, 0, len(c.lifecycle))
			for entry := range c.lifecycle {
				entries = append(entries, entry)
			}
			c.lifecycleMu.Unlock()
			for _, entry := range entries {
				// The callback must not run under entry.mu: a callback that
				// calls its own cancel function needs entry.mu.Lock, which
				// deadlocks against the read lock held here.
				entry.mu.RLock()
				active := entry.active && entry.closed == change.closed
				call := entry.call
				entry.mu.RUnlock()
				if active {
					call(change.id)
				}
			}
		}
	}
}
func (t *transaction) lifecycleChanges() []lifecycleChange {
	batch := &lifecycleBatch{}
	record := func(tx *transaction) {
		if tx.session.SessionId == "" {
			return
		}
		old, ok, _ := read[api.PlaybackSession](tx.snap, storage.PlaybackSessions, tx.session.SessionId)
		if !ok {
			return
		}
		if old.State != "closed" && tx.session.State == "closed" {
			batch.changes = append(batch.changes, lifecycleChange{id: tx.session.SessionId, closed: true})
		}
		before, _, _ := read[api.PlaybackRuntimeRecord](tx.snap, storage.PlaybackRuntime, tx.session.SessionId)
		entry := func(v *string) string {
			if v == nil {
				return ""
			}
			return *v
		}
		if entry(before.CurrentEntryId) != entry(tx.runtime.CurrentEntryId) || old.TargetDeviceId != tx.session.TargetDeviceId || old.AuthorityEpoch != tx.session.AuthorityEpoch {
			batch.changes = append(batch.changes, lifecycleChange{id: tx.session.SessionId})
		}
	}
	record(t)
	for _, other := range t.others {
		record(other)
	}
	return batch.changes
}
