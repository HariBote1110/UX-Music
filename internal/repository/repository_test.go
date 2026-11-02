package repository

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"
)

type engineCase struct {
	name   string
	open   func(string, Options) (Repository, error)
	points []CrashPoint
}

func engines() []engineCase {
	return append([]engineCase{{"sqlite", OpenSQLite, []CrashPoint{BeforeTransaction, AfterEntities, AfterChangeLog, AfterReceipts, AfterOutbox, AfterJobs, AfterAppends, BeforeCommit, AfterCommit}}}, candidateEngines()...)
}
func mustOpen(t *testing.T, e engineCase, dir string, o Options) Repository {
	t.Helper()
	r, err := e.open(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}
func mustSnapshot(t *testing.T, r Repository) Snapshot {
	t.Helper()
	s, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func mixed(value string) CommitRequest {
	return CommitRequest{
		Entities:  []EntityChange{{Collection: "tracks", ID: "a", Value: []byte(value)}},
		ChangeLog: []ChangeLogEntry{{Collection: "tracks", ID: "a", Value: []byte(value)}},
		Receipts:  []Receipt{{Key: "request", Response: []byte(value), ExpiresAt: time.Now().Add(time.Hour)}},
		Outbox:    []OutboxMessage{{ID: "message", Value: []byte(value)}}, Jobs: []JobRecord{{ID: "job", Value: []byte(value)}},
		Appends: []AppendRecord{{Stream: "history", Value: []byte(value)}},
	}
}
func assertMixed(t *testing.T, s Snapshot, value string, rev string, n int) {
	t.Helper()
	if err := checkMixed(s, value, rev, n); err != nil {
		t.Fatal(err)
	}
}
func checkMixed(s Snapshot, value string, rev string, n int) error {
	if s.Revision() != rev {
		return fmt.Errorf("revision %s, want %s", s.Revision(), rev)
	}
	v, ok := s.Get("tracks", "a")
	if !ok || string(v) != value {
		return fmt.Errorf("entity %q", v)
	}
	receipt, ok := s.Receipt("request")
	if !ok || string(receipt.Response) != value {
		return errors.New("receipt torn")
	}
	out := s.PendingOutbox()
	if len(out) != 1 || string(out[0].Value) != value {
		return errors.New("outbox torn")
	}
	job, ok := s.Job("job")
	if !ok || string(job.Value) != value {
		return errors.New("job torn")
	}
	log, _ := s.ChangeLog("", 100)
	rows, _ := s.ScanStream("history", "", 100)
	if len(log) != n || len(rows) != n || string(log[n-1].Value) != value || string(rows[n-1].Value) != value {
		return errors.New("append/log torn")
	}
	if err := s.Err(); err != nil {
		return err
	}
	return nil
}
func TestAtomicCommitMixed(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			var notified []string
			unsub := r.Subscribe(func(result CommitResult) {
				s, err := r.Snapshot(context.Background())
				if err != nil {
					t.Error(err)
					return
				}
				defer s.Close()
				if s.Revision() != result.Revision {
					t.Error("published before durable state")
				}
				notified = append(notified, result.Revision)
			})
			defer unsub()
			req := mixed("old")
			req.ExpectedRevision = "0"
			result, err := r.Commit(context.Background(), req)
			if err != nil || result.Revision != "1" {
				t.Fatalf("commit %v %v", result, err)
			}
			old := mustSnapshot(t, r)
			assertMixed(t, old, "old", "1", 1)
			req = mixed("new")
			req.ExpectedRevision = "0"
			result, err = r.Commit(context.Background(), req)
			var conflict *RevisionConflictError
			if !errors.Is(err, ErrRevisionConflict) || !errors.As(err, &conflict) || conflict.CurrentRevision != "1" || result.Revision != "1" {
				t.Fatalf("conflict %v %v", result, err)
			}
			assertMixed(t, mustSnapshot(t, r), "old", "1", 1)
			req.ExpectedRevision = "1"
			if _, err = r.Commit(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			assertMixed(t, mustSnapshot(t, r), "new", "2", 2)
			assertMixed(t, old, "old", "1", 1)
			if !reflect.DeepEqual(notified, []string{"1", "2"}) {
				t.Fatal(notified)
			}
		})
	}
}
func TestCrashRecoveryMixed(t *testing.T) {
	for _, e := range engines() {
		for _, point := range e.points {
			t.Run(e.name+"/"+string(point), func(t *testing.T) {
				dir := t.TempDir()
				var armed bool
				injected := errors.New("simulated crash")
				r := mustOpen(t, e, dir, Options{CrashHook: func(p CrashPoint) error {
					if armed && p == point {
						return injected
					}
					return nil
				}})
				if _, err := r.Commit(context.Background(), mixed("old")); err != nil {
					t.Fatal(err)
				}
				armed = true
				var published bool
				r.Subscribe(func(CommitResult) { published = true })
				_, err := r.Commit(context.Background(), mixed("new"))
				if !errors.Is(err, injected) {
					t.Fatalf("hook not reached: %v", err)
				}
				if published {
					t.Fatal("failed commit published")
				}
				r.Close()
				r2 := mustOpen(t, e, dir, Options{})
				s := mustSnapshot(t, r2)
				switch s.Revision() {
				case "1":
					assertMixed(t, s, "old", "1", 1)
				case "2":
					assertMixed(t, s, "new", "2", 2)
				default:
					t.Fatal(s.Revision())
				}
				s.Close()
				if _, err := r2.Commit(context.Background(), mixed("next")); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
func TestImmutableReadCopies(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			req := mixed("value")
			if _, err := r.Commit(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			req.Entities[0].Value[0] = 'X'
			s := mustSnapshot(t, r)
			mutate := func(v []byte) {
				if len(v) > 0 {
					v[0] = 'X'
				}
			}
			v, _ := s.Get("tracks", "a")
			mutate(v)
			list, _ := s.List("tracks", ListOptions{Limit: 100})
			mutate(list[0].Value)
			receipt, _ := s.Receipt("request")
			mutate(receipt.Response)
			mutate(s.PendingOutbox()[0].Value)
			job, _ := s.Job("job")
			mutate(job.Value)
			rows, _ := s.ScanStream("history", "", 100)
			mutate(rows[0].Value)
			log, _ := s.ChangeLog("", 100)
			mutate(log[0].Value)
			assertMixed(t, s, "value", "1", 1)
			if _, err := r.Commit(context.Background(), mixed("new")); err != nil {
				t.Fatal(err)
			}
			assertMixed(t, s, "value", "1", 1)
		})
	}
}
func TestAtomicCommitConcurrent(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			var wg sync.WaitGroup
			var eventsMu sync.Mutex
			var events []string
			r.Subscribe(func(c CommitResult) { eventsMu.Lock(); defer eventsMu.Unlock(); events = append(events, c.Revision) })
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < 15; j++ {
						if _, err := r.Commit(context.Background(), mixed(fmt.Sprintf("%d/%d", i, j))); err != nil {
							t.Error(err)
						}
						s, err := r.Snapshot(context.Background())
						if err != nil {
							t.Error(err)
							return
						}
						rows, _ := s.ScanStream("history", "", 1000)
						if fmt.Sprint(len(rows)) != s.Revision() {
							t.Error("torn snapshot")
						}
						value, exists := s.Get("tracks", "a")
						if !exists {
							t.Error("missing committed entity")
							s.Close()
							return
						}
						if err := checkMixed(s, string(value), s.Revision(), len(rows)); err != nil {
							t.Error(err)
						}
						if s.Err() != nil {
							t.Error(s.Err())
						}
						s.Close()
					}
				}()
			}
			wg.Wait()
			if len(events) != 60 {
				t.Fatal("missing commit notifications", len(events))
			}
			for i, v := range events {
				if v != fmt.Sprint(i+1) {
					t.Fatal(events)
				}
			}
		})
	}
}
func TestAtomicCommitPagingAndCancellation(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			req := CommitRequest{}
			for _, id := range []string{"c", "a", "b"} {
				req.Entities = append(req.Entities, EntityChange{Collection: "tracks", ID: id, Value: []byte(id)})
			}
			req.Receipts = []Receipt{{Key: "expired", ExpiresAt: time.Now().Add(-time.Hour)}}
			if _, err := r.Commit(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			s := mustSnapshot(t, r)
			page, next := s.List("tracks", ListOptions{Limit: 2})
			if len(page) != 2 || page[0].ID != "a" || page[1].ID != "b" || next != "b" {
				t.Fatalf("page %v %q", page, next)
			}
			page, next = s.List("tracks", ListOptions{After: next, Limit: 2})
			if len(page) != 1 || page[0].ID != "c" || next != "" {
				t.Fatal("last page")
			}
			if _, ok := s.Receipt("expired"); ok {
				t.Fatal("expired receipt")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := r.Commit(ctx, mixed("cancelled")); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if _, err := r.Commit(context.Background(), CommitRequest{Entities: []EntityChange{{Collection: "tracks", ID: "b", Delete: true}}}); err != nil {
				t.Fatal(err)
			}
			if _, ok := mustSnapshot(t, r).Get("tracks", "b"); ok {
				t.Fatal("not deleted")
			}
		})
	}
}

func TestAtomicCommitLargePageLimit(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			req := mixed("first")
			if _, err := r.Commit(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Commit(t.Context(), mixed("second")); err != nil {
				t.Fatal(err)
			}
			s := mustSnapshot(t, r)
			maxInt := int(^uint(0) >> 1)
			rows, next := s.ScanStream("history", "1", maxInt)
			if len(rows) != 1 || next != "" || string(rows[0].Value) != "second" {
				t.Fatal("large stream limit")
			}
			logs, next := s.ChangeLog("1", maxInt)
			if len(logs) != 1 || next != "" {
				t.Fatal("large log limit")
			}
			entities, next := s.List("tracks", ListOptions{Limit: maxInt})
			if len(entities) != 1 || next != "" {
				t.Fatal("large entity limit")
			}
			if err := s.Err(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
