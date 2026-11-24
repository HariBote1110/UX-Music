package uploadservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

func stageBlob(t *testing.T, s *FileBlobStore, data []byte) (string, string) {
	t.Helper()
	ctx := context.Background()
	ref, err := s.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Append(ctx, ref, 0, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	return ref, fmt.Sprintf("%x", sha256.Sum256(data))
}
func TestDeleteBlobDurable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s := NewFileBlobStore(root)
	data := []byte("durable content")
	ref, hash := stageBlob(t, s, data)
	if err := s.Promote(ctx, ref, hash); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListBlobs(ctx)
	if err != nil || !reflect.DeepEqual(list, []string{hash}) {
		t.Fatal(list, err)
	}
	if err = s.WithBlobLock(ctx, hash, func() error { return s.DeleteBlob(ctx, hash) }); err != nil {
		t.Fatal(err)
	}
	s = NewFileBlobStore(root)
	if _, err = s.StatBlob(ctx, hash); err == nil {
		t.Fatal("deleted blob exists")
	}
	if err = s.DeleteBlob(ctx, hash); err != nil {
		t.Fatal(err)
	}
	list, err = s.ListBlobs(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if err = s.DeleteBlob(ctx, "../invalid"); err == nil {
		t.Fatal("invalid hash accepted")
	}
}
func TestPromoteDeleteRace(t *testing.T) {
	ctx := context.Background()
	s := NewFileBlobStore(t.TempDir())
	data := bytes.Repeat([]byte("content"), 1024)
	for i := 0; i < 100; i++ {
		ref, hash := stageBlob(t, s, data)
		start := make(chan struct{})
		errs := make(chan error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); <-start; errs <- s.Promote(ctx, ref, hash) }()
		go func() { defer wg.Done(); <-start; errs <- s.DeleteBlob(ctx, hash) }()
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		// A racing deletion may remove the complete file; any remaining file is whole.
		if f, err := s.OpenBlob(ctx, hash); err == nil {
			h := sha256.New()
			n, e := io.Copy(h, f)
			f.Close()
			if e != nil || n != int64(len(data)) || fmt.Sprintf("%x", h.Sum(nil)) != hash {
				t.Fatal("partial blob", e)
			}
		}
		if i%2 == 0 {
			if err := s.DeleteBlob(ctx, hash); err != nil {
				t.Fatal(err)
			}
			if _, err := s.StatBlob(ctx, hash); err == nil {
				t.Fatal("delete last: blob exists")
			}
		} else {
			ref, _ = stageBlob(t, s, data)
			if err := s.Promote(ctx, ref, hash); err != nil {
				t.Fatal(err)
			}
			st, err := s.StatBlob(ctx, hash)
			if err != nil || st.Size() != int64(len(data)) {
				t.Fatal("promote last", err)
			}
		}
	}
}
func TestBlobLockCancellation(t *testing.T) {
	s := NewFileBlobStore(t.TempDir())
	ctx := context.Background()
	_, hash := stageBlob(t, s, []byte("lock"))
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- s.WithBlobLock(ctx, hash, func() error { close(entered); <-release; return nil }) }()
	<-entered
	cancelled, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if err := s.WithBlobLock(cancelled, hash, func() error { t.Error("cancelled callback ran"); return nil }); err == nil {
		t.Error("missing cancellation")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBlobGuardExcludesPromote(t *testing.T) {
	s := NewFileBlobStore(t.TempDir())
	ctx := context.Background()
	data := []byte("guarded blob")
	ref, hash := stageBlob(t, s, data)
	if err := s.Promote(ctx, ref, hash); err != nil {
		t.Fatal(err)
	}
	ref, _ = stageBlob(t, s, data)
	promoted := make(chan error, 1)
	err := s.WithBlobLock(ctx, hash, func() error {
		go func() { promoted <- s.Promote(ctx, ref, hash) }()
		select {
		case err := <-promoted:
			t.Errorf("promoted inside guard: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		return s.DeleteBlob(ctx, hash)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = <-promoted; err != nil {
		t.Fatal(err)
	}
	if _, err = s.StatBlob(ctx, hash); err != nil {
		t.Fatal("promote last: missing blob", err)
	}
	s.locksMu.Lock()
	defer s.locksMu.Unlock()
	if len(s.locks) != 0 {
		t.Fatal("unused hash locks retained")
	}
}

func TestListBlobsOrder(t *testing.T) {
	s := NewFileBlobStore(t.TempDir())
	ctx := context.Background()
	want := []string{}
	for _, data := range [][]byte{[]byte("third"), []byte("first"), []byte("second")} {
		ref, hash := stageBlob(t, s, data)
		if err := s.Promote(ctx, ref, hash); err != nil {
			t.Fatal(err)
		}
		want = append(want, hash)
	}
	sort.Strings(want)
	got, err := s.ListBlobs(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
}

// Appends racing a Promote on the same reference must never produce a blob
// whose bytes do not hash to its name: the append either lands before the
// verification (and the promote fails) or after the rename (and the append
// fails), but never in between.
func TestPromoteAppendRaceKeepsContentAddress(t *testing.T) {
	ctx := context.Background()
	s := NewFileBlobStore(t.TempDir())
	data := []byte("content addressed bytes")
	extra := []byte("extra")
	for i := 0; i < 20; i++ {
		ref, hash := stageBlob(t, s, data)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Append(ctx, ref, int64(len(data)), bytes.NewReader(extra), int64(len(extra)))
		}()
		_ = s.Promote(ctx, ref, hash)
		wg.Wait()
		f, err := s.OpenBlob(ctx, hash)
		if err != nil {
			continue // the append won: promote refused the changed bytes
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(got)) != hash {
			t.Fatal("promoted blob does not hash to its name")
		}
	}
}
