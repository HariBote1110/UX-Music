//go:build repository_bench_candidates

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type documentState struct {
	Revision            uint64
	CollectionRevisions map[string]uint64
	Entities            map[string]map[string][]byte
	Receipts            map[string]Receipt
	Outbox              map[string]OutboxMessage
	Jobs                map[string]JobRecord
	Streams             map[string][]StreamEntry
	Log                 []ChangeLogEntry
}
type commitDocument struct {
	Version    int
	Generation uint64
	Checksum   string
	Body       json.RawMessage
}
type jsonRepository struct {
	mu                sync.RWMutex
	writeMu           sync.Mutex
	dir               string
	state             *documentState
	document          []byte
	options           Options
	subscribers       subscribers
	closed, uncertain bool
}

func emptyState() *documentState {
	return &documentState{Entities: map[string]map[string][]byte{}, Receipts: map[string]Receipt{}, Outbox: map[string]OutboxMessage{}, Jobs: map[string]JobRecord{}, Streams: map[string][]StreamEntry{}}
}
func decodeDocument(data []byte) (*documentState, error) {
	var d commitDocument
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(d.Body)
	if d.Version != 1 || d.Generation == 0 || d.Checksum != hex.EncodeToString(hash[:]) {
		return nil, errors.New("invalid commit document checksum or version")
	}
	s := emptyState()
	if err := json.Unmarshal(d.Body, s); err != nil {
		return nil, err
	}
	if s.Revision != d.Generation || s.Entities == nil || s.Receipts == nil || s.Outbox == nil || s.Jobs == nil || s.Streams == nil {
		return nil, errors.New("invalid generation or state")
	}
	return s, nil
}
func OpenJSON(directory string, options Options) (Repository, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	r := &jsonRepository{dir: directory, state: emptyState(), options: options}
	var found bool
	var loadErr error
	for _, name := range []string{"commit.json", "commit.previous.json"} {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		found = true
		if err != nil {
			// commit.json may still hold the newest committed generation
			// intact; silently falling back to the previous generation would
			// roll the store back, and a later commit would destroy that
			// generation. Only undecodable content falls back (below).
			if name == "commit.json" {
				return nil, fmt.Errorf("read commit document: %w", err)
			}
			loadErr = err
			continue
		}
		s, err := decodeDocument(data)
		if err != nil {
			loadErr = err
			continue
		}
		if s.Revision > r.state.Revision {
			r.state = s
			r.document = data
		}
	}
	if found && r.state.Revision == 0 {
		return nil, fmt.Errorf("no valid commit generation: %w", loadErr)
	}
	return r, nil
}
func (r *jsonRepository) Subscribe(fn func(CommitResult)) func() { return r.subscribers.add(fn) }
func (r *jsonRepository) Close() error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}
func (r *jsonRepository) Snapshot(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return nil, ErrClosed
	}
	if r.uncertain {
		return nil, ErrRecoveryRequired
	}
	return &jsonSnapshot{state: r.state, at: time.Now()}, nil
}
func copyMap[K comparable, V any](src map[K]V) map[K]V {
	dst := make(map[K]V, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
func applyDocument(old *documentState, req CommitRequest) *documentState {
	s := &documentState{Revision: old.Revision + 1, CollectionRevisions: copyMap(old.CollectionRevisions), Entities: copyMap(old.Entities), Receipts: copyMap(old.Receipts), Outbox: copyMap(old.Outbox), Jobs: copyMap(old.Jobs), Streams: copyMap(old.Streams), Log: old.Log}
	changed := map[string]bool{}
	for _, v := range req.Entities {
		if !changed[v.Collection] {
			s.Entities[v.Collection] = copyMap(s.Entities[v.Collection])
			changed[v.Collection] = true
		}
		s.CollectionRevisions[v.Collection] = s.Revision
		if v.Delete {
			delete(s.Entities[v.Collection], v.ID)
		} else {
			s.Entities[v.Collection][v.ID] = clone(v.Value)
		}
	}
	for _, v := range req.Receipts {
		v.Response = clone(v.Response)
		s.Receipts[v.Key] = v
	}
	for _, v := range req.Outbox {
		v.Value = clone(v.Value)
		s.Outbox[v.ID] = v
	}
	for _, v := range req.Jobs {
		v.Value = clone(v.Value)
		s.Jobs[v.ID] = v
	}
	if len(req.ChangeLog) > 0 {
		s.Log = append([]ChangeLogEntry{}, old.Log...)
		for _, v := range req.ChangeLog {
			v.Sequence = strconv.Itoa(len(s.Log) + 1)
			v.Value = clone(v.Value)
			s.Log = append(s.Log, v)
		}
	}
	changed = map[string]bool{}
	for _, v := range req.Appends {
		if !changed[v.Stream] {
			s.Streams[v.Stream] = append([]StreamEntry{}, s.Streams[v.Stream]...)
			changed[v.Stream] = true
		}
		s.Streams[v.Stream] = append(s.Streams[v.Stream], StreamEntry{Key: strconv.Itoa(len(s.Streams[v.Stream]) + 1), Value: clone(v.Value)})
	}
	return s
}
func (r *jsonRepository) Commit(ctx context.Context, req CommitRequest) (CommitResult, error) {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	r.mu.RLock()
	closed, uncertain, old := r.closed, r.uncertain, r.state
	r.mu.RUnlock()
	if closed {
		return CommitResult{}, ErrClosed
	}
	if uncertain {
		return CommitResult{}, ErrRecoveryRequired
	}
	if err := ctx.Err(); err != nil {
		return CommitResult{}, err
	}
	rev := strconv.FormatUint(old.Revision, 10)
	if req.ExpectedRevision != "" && req.ExpectedRevision != rev {
		return CommitResult{Revision: rev}, &RevisionConflictError{rev}
	}
	if old.Revision >= math.MaxInt64 {
		return CommitResult{}, errors.New("revision exhausted")
	}
	s := applyDocument(old, req)
	body, err := json.Marshal(s)
	if err != nil {
		return CommitResult{}, err
	}
	hash := sha256.Sum256(body)
	data, err := json.Marshal(commitDocument{1, s.Revision, hex.EncodeToString(hash[:]), body})
	if err != nil {
		return CommitResult{}, err
	}
	// Preserve exactly one previous generation, using the last verified document.
	if len(r.document) > 0 {
		if err = replaceDurably(r.dir, "commit.previous.json", r.document); err != nil {
			return CommitResult{}, err
		}
	}
	if err = r.options.hit(BeforeTempWrite); err != nil {
		return CommitResult{}, err
	}
	f, err := os.CreateTemp(r.dir, ".commit-*")
	if err != nil {
		return CommitResult{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterTempWrite); err != nil {
		return CommitResult{}, err
	}
	if err = f.Sync(); err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterFileSync); err != nil {
		return CommitResult{}, err
	}
	if err = f.Close(); err != nil {
		return CommitResult{}, err
	}
	if err = ctx.Err(); err != nil {
		return CommitResult{}, err
	}
	if err = os.Rename(f.Name(), filepath.Join(r.dir, "commit.json")); err != nil {
		return CommitResult{}, err
	}
	failUncertain := func(err error) (CommitResult, error) {
		r.mu.Lock()
		r.uncertain = true
		r.mu.Unlock()
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterRename); err != nil {
		return failUncertain(err)
	}
	if err = r.options.hit(BeforeDirectorySync); err != nil {
		return failUncertain(err)
	}
	if err = syncDirectory(r.dir); err != nil {
		return failUncertain(err)
	}
	r.mu.Lock()
	r.state = s
	r.document = data
	r.mu.Unlock()
	result := CommitResult{strconv.FormatUint(s.Revision, 10)}
	r.subscribers.publish(result)
	return result, nil
}

func replaceDurably(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".repository-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDirectory(dir)
}
