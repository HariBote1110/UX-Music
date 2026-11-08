//go:build repository_bench_candidates

package repository

import (
	"sort"
	"strconv"
	"sync"
	"time"
)

type jsonSnapshot struct {
	state  *documentState
	at     time.Time
	mu     sync.Mutex
	err    error
	closed bool
}

func (s *jsonSnapshot) Revision() string { return strconv.FormatUint(s.state.Revision, 10) }
func (s *jsonSnapshot) CollectionRevision(collections ...string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return ""
	}
	var rev uint64
	for _, c := range collections {
		rev = max(rev, s.state.CollectionRevisions[c])
	}
	return strconv.FormatUint(rev, 10)
}
func (s *jsonSnapshot) Close() error { s.mu.Lock(); defer s.mu.Unlock(); s.closed = true; return nil }
func (s *jsonSnapshot) Err() error   { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *jsonSnapshot) ready() bool {
	if s.closed && s.err == nil {
		s.err = ErrClosed
	}
	return s.err == nil
}
func (s *jsonSnapshot) Get(collection, id string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return nil, false
	}
	v, ok := s.state.Entities[collection][id]
	return clone(v), ok
}
func (s *jsonSnapshot) List(collection string, o ListOptions) ([]Entity, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Entity{}
	if !s.ready() {
		return out, ""
	}
	keys := []string{}
	for k := range s.state.Entities[collection] {
		if k > o.After {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	next := ""
	if len(keys) > pageLimit(o.Limit) {
		keys = keys[:pageLimit(o.Limit)]
		next = keys[len(keys)-1]
	}
	for _, id := range keys {
		out = append(out, Entity{collection, id, clone(s.state.Entities[collection][id])})
	}
	return out, next
}
func (s *jsonSnapshot) Receipt(key string) (Receipt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return Receipt{}, false
	}
	v, ok := s.state.Receipts[key]
	v.Response = clone(v.Response)
	return v, ok && (v.ExpiresAt.IsZero() || v.ExpiresAt.After(s.at))
}
func (s *jsonSnapshot) PendingOutbox() []OutboxMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []OutboxMessage{}
	if !s.ready() {
		return out
	}
	for _, v := range s.state.Outbox {
		if !v.Delivered {
			v.Value = clone(v.Value)
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *jsonSnapshot) Job(id string) (JobRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return JobRecord{}, false
	}
	v, ok := s.state.Jobs[id]
	v.Value = clone(v.Value)
	return v, ok
}
func (s *jsonSnapshot) ScanStream(stream, after string, limit int) ([]StreamEntry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []StreamEntry{}
	if !s.ready() {
		return out, ""
	}
	n, err := cursor(after)
	if err != nil {
		s.err = err
		return out, ""
	}
	rows := s.state.Streams[stream]
	if n >= int64(len(rows)) {
		return out, ""
	}
	end := n + int64(min(pageLimit(limit), len(rows)-int(n)))
	next := ""
	if end < int64(len(rows)) {
		next = rows[end-1].Key
	} else {
		end = int64(len(rows))
	}
	for _, v := range rows[n:end] {
		v.Value = clone(v.Value)
		out = append(out, v)
	}
	return out, next
}
func (s *jsonSnapshot) ChangeLog(after string, limit int) ([]ChangeLogEntry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ChangeLogEntry{}
	if !s.ready() {
		return out, ""
	}
	n, err := cursor(after)
	if err != nil {
		s.err = err
		return out, ""
	}
	if n >= int64(len(s.state.Log)) {
		return out, ""
	}
	end := n + int64(min(pageLimit(limit), len(s.state.Log)-int(n)))
	next := ""
	if end < int64(len(s.state.Log)) {
		next = s.state.Log[end-1].Sequence
	} else {
		end = int64(len(s.state.Log))
	}
	for _, v := range s.state.Log[n:end] {
		v.Value = clone(v.Value)
		out = append(out, v)
	}
	return out, next
}
