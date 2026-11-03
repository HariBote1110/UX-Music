package phase3adapters

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTicker struct {
	ch      chan time.Time
	stopped chan struct{}
	once    sync.Once
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }
func (t *fakeTicker) Stop()               { t.once.Do(func() { close(t.stopped) }) }
func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
		var zero T
		return zero
	}
}
func TestStartReconcileThenSchedules(t *testing.T) {
	c := fixture(t)
	data := []byte("orphan")
	hash := hashBytes(data)
	ref, err := c.blobs.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = c.blobs.Append(context.Background(), ref, 0, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err = c.blobs.Promote(context.Background(), ref, hash); err != nil {
		t.Fatal(err)
	}
	path, err := c.blobs.BlobPath(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	definitions := c.tasks()
	wantIntervals := []time.Duration{time.Minute, 5 * time.Minute, 6 * time.Hour, 15 * time.Minute}
	gotIntervals := []time.Duration{}
	for _, task := range definitions {
		gotIntervals = append(gotIntervals, task.interval)
	}
	if !reflect.DeepEqual(gotIntervals, wantIntervals) {
		t.Fatal(gotIntervals)
	}
	calls := make(chan string, 20)
	tasks := append([]scheduledTask(nil), definitions...)
	for i := range tasks {
		name := tasks[i].name
		tasks[i].run = func(context.Context) error {
			calls <- name
			if name == definitions[0].name {
				return errors.New("secret-token /private/path")
			}
			return nil
		}
	}

	tickers := map[time.Duration]*fakeTicker{}
	c.options.NewTicker = func(interval time.Duration) Ticker {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error("ticker created before reconciliation")
		}
		ticker := &fakeTicker{ch: make(chan time.Time, 4), stopped: make(chan struct{})}
		tickers[interval] = ticker
		return ticker
	}
	var logs bytes.Buffer
	c.options.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	if err = c.start(context.Background(), tasks); err != nil {
		t.Fatal(err)
	}
	if err = c.Start(context.Background()); err == nil {
		t.Fatal("started twice")
	}
	for _, task := range definitions {
		tickers[task.interval].ch <- time.Now()
		if got := await(t, calls); got != task.name {
			t.Fatal(got)
		}
	}
	// A failed task must run again, with the other tasks still alive.
	tickers[definitions[0].interval].ch <- time.Now()
	if got := await(t, calls); got != definitions[0].name {
		t.Fatal(got)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	for _, ticker := range tickers {
		await(t, ticker.stopped)
	}
	if strings.Contains(logs.String(), "secret-token") || strings.Contains(logs.String(), "/private") {
		t.Fatal("unredacted task failure")
	}
	if err = c.Start(context.Background()); err == nil {
		t.Fatal("started after close")
	}
}

func hashBytes(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestPeerReachableDebounceAndClose(t *testing.T) {
	var ticks int64
	c := fixtureRuntime(t, Runtime{}, func(o *Options) { o.Clock = func() time.Time { return time.Unix(1800000000+ticks, 0) } })
	calls := make(chan struct{}, 4)
	c.runAuto = func(ctx context.Context) error { calls <- struct{}{}; return nil }
	if err := c.start(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	c.deviceOptions.OnPeerReachable("dev_a")
	await(t, calls)
	c.deviceOptions.OnPeerReachable("dev_a")
	c.deviceOptions.OnPeerReachable("dev_b")
	await(t, calls)
	ticks += int64((30 * time.Second) / time.Second)
	c.deviceOptions.OnPeerReachable("dev_a")
	await(t, calls)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c.deviceOptions.OnPeerReachable("dev_a")
	c.deviceOptions.OnPeerReachable("dev_c")
	if len(calls) != 0 {
		t.Fatal("callback after Close or debounce failure")
	}
}

func TestPeerReachableCloseDrains(t *testing.T) {
	c := fixture(t)
	entered, stopped := make(chan struct{}), make(chan struct{})
	c.runAuto = func(ctx context.Context) error { close(entered); <-ctx.Done(); close(stopped); return nil }
	if err := c.start(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	c.deviceOptions.OnPeerReachable("dev_peer")
	await(t, entered)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("Close did not drain RunAuto")
	}
}
