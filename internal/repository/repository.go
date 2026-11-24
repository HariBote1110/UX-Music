// Package repository owns durable, atomic application commits.
package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrRevisionConflict = errors.New("repository revision conflict")
	ErrClosed           = errors.New("repository closed")
	ErrRecoveryRequired = errors.New("repository must be reopened after an uncertain commit")
)

type RevisionConflictError struct{ CurrentRevision string }

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("%v: current revision %s", ErrRevisionConflict, e.CurrentRevision)
}
func (e *RevisionConflictError) Unwrap() error { return ErrRevisionConflict }

// Repository serialises commits. Subscribers run synchronously in commit order,
// after durability; they may read snapshots, but must not call Commit or Close.
// Close every snapshot promptly to allow SQLite WAL checkpoints.
type Repository interface {
	Snapshot(context.Context) (Snapshot, error)
	Commit(context.Context, CommitRequest) (CommitResult, error)
	Subscribe(func(CommitResult)) func()
	Close() error
}

// Snapshot fixes both the revision and receipt expiry clock at acquisition.
// Returned bytes belong to the caller. Err must be checked after reads because
// the value-only read methods cannot return storage errors directly.
type Snapshot interface {
	Revision() string
	// CollectionRevision returns the highest revision at which any of the named
	// collections had an entity written or deleted ("0" if none). Values share the
	// Revision() sequence, so they compare with it and with each other.
	CollectionRevision(collections ...string) string
	Get(collection, id string) ([]byte, bool)
	List(collection string, options ListOptions) ([]Entity, string)
	Receipt(dedupKey string) (Receipt, bool)
	PendingOutbox() []OutboxMessage
	Job(id string) (JobRecord, bool)
	ScanStream(stream, after string, limit int) ([]StreamEntry, string)
	ChangeLog(after string, limit int) ([]ChangeLogEntry, string)
	Err() error
	Close() error
}

type Entity struct {
	Collection, ID string
	Value          []byte
}
type EntityChange struct {
	Collection, ID string
	Value          []byte
	Delete         bool
}
type ListOptions struct {
	After string
	Limit int
}
type ChangeLogEntry struct {
	Sequence, Collection, ID string
	Value                    []byte
	Delete                   bool
}
type Receipt struct {
	Key       string
	Response  []byte
	ExpiresAt time.Time
}
type OutboxMessage struct {
	ID        string
	Value     []byte
	Delivered bool
}
type JobRecord struct {
	ID    string
	Value []byte
}
type AppendRecord struct {
	Stream string
	Value  []byte
}
type StreamEntry struct {
	Key   string
	Value []byte
}
type CommitRequest struct {
	ExpectedRevision string
	Entities         []EntityChange
	ChangeLog        []ChangeLogEntry
	Receipts         []Receipt
	Outbox           []OutboxMessage
	Jobs             []JobRecord
	Appends          []AppendRecord
}
type CommitResult struct{ Revision string }

type CrashPoint string

const (
	BeforeTempWrite     CrashPoint = "before_temp_write"
	AfterTempWrite      CrashPoint = "after_temp_write"
	AfterFileSync       CrashPoint = "after_file_sync"
	AfterRename         CrashPoint = "after_rename"
	BeforeDirectorySync CrashPoint = "before_directory_sync"
	BeforeTransaction   CrashPoint = "before_transaction"
	AfterEntities       CrashPoint = "after_entities"
	AfterChangeLog      CrashPoint = "after_change_log"
	AfterReceipts       CrashPoint = "after_receipts"
	AfterOutbox         CrashPoint = "after_outbox"
	AfterJobs           CrashPoint = "after_jobs"
	AfterAppends        CrashPoint = "after_appends"
	BeforeCommit        CrashPoint = "before_commit"
	AfterCommit         CrashPoint = "after_commit"
)

// Options provides deterministic crash injection. A hook error aborts the call
// without publishing; after a simulated crash the repository must be reopened.
type Options struct{ CrashHook func(CrashPoint) error }

func (o Options) hit(p CrashPoint) error {
	if o.CrashHook != nil {
		return o.CrashHook(p)
	}
	return nil
}

// Open opens the engine selected by BENCHMARK.md. JSON is a tagged candidate.
func Open(directory string, options Options) (Repository, error) {
	return OpenSQLite(directory, options)
}

type subscribers struct {
	mu      sync.Mutex
	next    uint64
	entries []subscription
}
type subscription struct {
	id uint64
	fn func(CommitResult)
}

func (s *subscribers) add(fn func(CommitResult)) func() {
	s.mu.Lock()
	s.next++
	id := s.next
	s.entries = append(s.entries, subscription{id, fn})
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, v := range s.entries {
			if v.id == id {
				s.entries = append(s.entries[:i], s.entries[i+1:]...)
				break
			}
		}
	}
}
func (s *subscribers) publish(result CommitResult) {
	s.mu.Lock()
	entries := append([]subscription(nil), s.entries...)
	s.mu.Unlock()
	for _, v := range entries {
		// The commit is already durable: one panicking subscriber must not
		// stop the remaining subscribers from observing it, nor make the
		// committer see a panic for a commit that actually applied.
		func() {
			defer func() { _ = recover() }()
			v.fn(result)
		}()
	}
}
func pageLimit(n int) int {
	if n <= 0 {
		return 100
	}
	if n == int(^uint(0)>>1) {
		return n - 1
	}
	return n
}
func clone(v []byte) []byte {
	if v == nil {
		return nil
	}
	return append([]byte{}, v...)
}
