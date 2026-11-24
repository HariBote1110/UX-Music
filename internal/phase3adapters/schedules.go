package phase3adapters

import (
	"context"
	"time"
	"ux-music-sidecar/internal/apicore"
)

type Ticker interface {
	C() <-chan time.Time
	Stop()
}
type wallTicker struct{ *time.Ticker }

func (t wallTicker) C() <-chan time.Time { return t.Ticker.C }
func newTicker(d time.Duration) Ticker   { return wallTicker{time.NewTicker(d)} }

type scheduledTask struct {
	name     string
	interval time.Duration
	run      func(context.Context) error
}

func (c *Composition) tasks() []scheduledTask {
	return []scheduledTask{
		{"expireUploads", time.Minute, func(ctx context.Context) error { _, err := c.upload.ExpireUploads(ctx); return err }},
		{"expireSnapshots", 5 * time.Minute, c.protocol.ExpireSnapshots},
		{"compactTombstones", 6 * time.Hour, func(ctx context.Context) error { _, err := c.protocol.CompactTombstones(ctx); return err }},
		{"runAuto", 15 * time.Minute, c.runner.RunAuto},
	}
}
func (c *Composition) Start(ctx context.Context) error { return c.start(ctx, c.tasks()) }
func (c *Composition) start(ctx context.Context, tasks []scheduledTask) error {
	// The lock is released around Reconcile below, so it cannot be released
	// by a deferred unlock: a panic in Reconcile would then surface as a
	// fatal unlock-of-unlocked-mutex instead of the original panic.
	c.mu.Lock()
	if c.closed || c.started || !c.attached {
		c.mu.Unlock()
		return apicore.PreconditionFailed()
	}
	// Reconcile invokes lateLeases, so release the lifecycle lock around I/O.
	c.started = true
	lifetime, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.lifetime = lifetime
	c.wg.Add(1)
	c.mu.Unlock()
	_, err := c.downloads.Reconcile(lifetime)
	c.mu.Lock()
	c.wg.Done()
	if err != nil {
		cancel()
		c.started = false
		c.mu.Unlock()
		return err
	}
	if c.closed || lifetime.Err() != nil {
		cancel()
		c.started = false
		c.mu.Unlock()
		return apicore.Cancelled()
	}
	for _, task := range tasks {
		ticker := c.options.NewTicker(task.interval)
		c.wg.Add(1)
		go func(task scheduledTask, ticker Ticker) {
			defer c.wg.Done()
			defer ticker.Stop()
			for {
				select {
				case <-lifetime.Done():
					return
				case <-ticker.C():
					if lifetime.Err() != nil {
						return
					}
					if err := task.run(lifetime); err != nil {
						c.logFailure(task.name)
					}
				}
			}
		}(task, ticker)
	}
	c.mu.Unlock()
	return nil
}

func (c *Composition) peerReachable(deviceID string) {
	c.mu.Lock()
	if c.closed || !c.started || c.lifetime == nil || c.lifetime.Err() != nil {
		c.mu.Unlock()
		return
	}
	now := c.options.Clock()
	if last, ok := c.peerRuns[deviceID]; ok && now.Sub(last) < 30*time.Second {
		c.mu.Unlock()
		return
	}
	c.peerRuns[deviceID] = now
	ctx, run := c.lifetime, c.runAuto
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		if err := run(ctx); err != nil {
			c.logFailure("peerReachable")
		}
	}()
}
