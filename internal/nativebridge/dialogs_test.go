package nativebridge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestDialogBrokerFlow(t *testing.T) {
	var b *DialogBroker
	b = NewDialogBroker(func(id uint64, kind string, opts []byte) { go b.Resolve(id, []byte(`{"paths":["/tmp/a"]}`)) }, func() bool { return true })
	paths, err := b.Request(context.Background(), "openFile", map[string]string{"title": "Pick"})
	if err != nil || len(paths) != 1 || paths[0] != "/tmp/a" {
		t.Fatalf("%v %v", paths, err)
	}
	b = NewDialogBroker(func(id uint64, kind string, opts []byte) { go b.Resolve(id, []byte(`{"cancelled":true}`)) }, func() bool { return true })
	paths, err = b.Request(context.Background(), "openDirectory", nil)
	if err != nil || paths != nil {
		t.Fatalf("cancel: %v %v", paths, err)
	}
	b = NewDialogBroker(func(id uint64, kind string, opts []byte) { go b.Resolve(id, []byte(`{"error":"denied"}`)) }, func() bool { return true })
	_, err = b.Request(context.Background(), "openFile", nil)
	if err == nil || err.Error() != "denied" {
		t.Fatal(err)
	}
	b = NewDialogBroker(nil, func() bool { return false })
	_, err = b.Request(context.Background(), "openFile", nil)
	if !errors.Is(err, ErrNoDialogHandler) {
		t.Fatal(err)
	}
	b.Resolve(999, []byte(`{"paths":["ignored"]}`))
}
func TestDialogBrokerCancellationAndOrder(t *testing.T) {
	var mu sync.Mutex
	ids := make([]uint64, 0, 2)
	ready := make(chan struct{})
	b := NewDialogBroker(func(id uint64, _ string, _ []byte) {
		mu.Lock()
		ids = append(ids, id)
		if len(ids) == 2 {
			close(ready)
		}
		mu.Unlock()
	}, func() bool { return true })
	type outcome struct {
		paths []string
		err   error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() { p, e := b.Request(context.Background(), "openFile", nil); results <- outcome{p, e} }()
	}
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("requests not sent")
	}
	mu.Lock()
	first, second := ids[0], ids[1]
	mu.Unlock()
	b.Resolve(second, []byte(`{"paths":["second"]}`))
	b.Resolve(first, []byte(`{"paths":["first"]}`))
	seen := map[string]bool{}
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		seen[r.paths[0]] = true
	}
	if !seen["first"] || !seen["second"] {
		t.Fatal(seen)
	}
	sent := make(chan uint64, 1)
	b = NewDialogBroker(func(id uint64, _ string, _ []byte) { sent <- id }, func() bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := b.Request(ctx, "openFile", nil); done <- err }()
	id := <-sent
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	b.mu.Lock()
	_, exists := b.pending[id]
	b.mu.Unlock()
	if exists {
		t.Fatal("pending request leaked")
	}
	b.Resolve(id, []byte(`{"paths":["late"]}`))
}

func TestDialogBrokerIDsRemainDistinctAcrossInstances(t *testing.T) {
	ids := make(chan uint64, 2)
	first := NewDialogBroker(func(id uint64, _ string, _ []byte) { ids <- id }, func() bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = first.Request(ctx, "openFile", nil) }()
	firstID := <-ids
	cancel()
	<-done
	second := NewDialogBroker(func(id uint64, _ string, _ []byte) { ids <- id }, func() bool { return true })
	ctx, cancel = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { defer close(done); _, _ = second.Request(ctx, "openFile", nil) }()
	secondID := <-ids
	cancel()
	<-done
	if firstID == secondID {
		t.Fatalf("reused dialog ID %d", firstID)
	}
}
