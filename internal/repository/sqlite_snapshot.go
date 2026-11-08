package repository

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

type sqliteSnapshot struct {
	mu       sync.Mutex
	tx       *sql.Tx
	revision string
	at       time.Time
	err      error
	closed   bool
}

func (s *sqliteSnapshot) Revision() string { return s.revision }
func (s *sqliteSnapshot) CollectionRevision(collections ...string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return ""
	}
	if len(collections) == 0 {
		return "0"
	}
	args := make([]any, len(collections))
	marks := make([]string, len(collections))
	for i, c := range collections {
		args[i] = c
		marks[i] = "?"
	}
	var rev int64
	err := s.tx.QueryRow("SELECT COALESCE(MAX(revision),0) FROM collection_revisions WHERE collection IN ("+strings.Join(marks, ",")+")", args...).Scan(&rev)
	s.record(err)
	return strconv.FormatInt(rev, 10)
}
func (s *sqliteSnapshot) Err() error { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *sqliteSnapshot) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	err := s.tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return err
}
func (s *sqliteSnapshot) ready() bool {
	if s.closed && s.err == nil {
		s.err = ErrClosed
	}
	return s.err == nil
}
func (s *sqliteSnapshot) record(err error) {
	if err != nil && s.err == nil {
		s.err = err
	}
}
func (s *sqliteSnapshot) Get(collection, id string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready() {
		return nil, false
	}
	var v []byte
	err := s.tx.QueryRow("SELECT value FROM entities WHERE collection=? AND id=?", collection, id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	s.record(err)
	return clone(v), err == nil
}
func (s *sqliteSnapshot) List(collection string, o ListOptions) ([]Entity, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Entity{}
	if !s.ready() {
		return out, ""
	}
	rows, err := s.tx.Query("SELECT id,value FROM entities WHERE collection=? AND id>? ORDER BY id LIMIT ?", collection, o.After, int64(pageLimit(o.Limit))+1)
	if err != nil {
		s.record(err)
		return out, ""
	}
	defer rows.Close()
	for rows.Next() {
		v := Entity{Collection: collection}
		if err = rows.Scan(&v.ID, &v.Value); err != nil {
			s.record(err)
			break
		}
		out = append(out, v)
	}
	s.record(rows.Err())
	if len(out) > pageLimit(o.Limit) {
		out = out[:pageLimit(o.Limit)]
		return out, out[len(out)-1].ID
	}
	return out, ""
}
func (s *sqliteSnapshot) Receipt(key string) (Receipt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := Receipt{Key: key}
	if !s.ready() {
		return v, false
	}
	var expires string
	err := s.tx.QueryRow("SELECT response,expires_at FROM receipts WHERE key=?", key).Scan(&v.Response, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Receipt{}, false
	}
	if err == nil {
		v.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	}
	s.record(err)
	return v, err == nil && (v.ExpiresAt.IsZero() || v.ExpiresAt.After(s.at))
}
func (s *sqliteSnapshot) PendingOutbox() []OutboxMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []OutboxMessage{}
	if !s.ready() {
		return out
	}
	rows, err := s.tx.Query("SELECT id,value FROM outbox WHERE delivered=0 ORDER BY id")
	if err != nil {
		s.record(err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var v OutboxMessage
		if err = rows.Scan(&v.ID, &v.Value); err != nil {
			s.record(err)
			break
		}
		out = append(out, v)
	}
	s.record(rows.Err())
	return out
}
func (s *sqliteSnapshot) Job(id string) (JobRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := JobRecord{ID: id}
	if !s.ready() {
		return v, false
	}
	err := s.tx.QueryRow("SELECT value FROM jobs WHERE id=?", id).Scan(&v.Value)
	if errors.Is(err, sql.ErrNoRows) {
		return JobRecord{}, false
	}
	s.record(err)
	return v, err == nil
}
func cursor(after string) (int64, error) {
	if after == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(after, 10, 64)
	if err == nil && n < 0 {
		err = errors.New("negative cursor")
	}
	return n, err
}
func (s *sqliteSnapshot) ScanStream(stream, after string, limit int) ([]StreamEntry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []StreamEntry{}
	if !s.ready() {
		return out, ""
	}
	n, err := cursor(after)
	if err != nil {
		s.record(err)
		return out, ""
	}
	rows, err := s.tx.Query("SELECT sequence,value FROM streams WHERE stream=? AND sequence>? ORDER BY sequence LIMIT ?", stream, n, int64(pageLimit(limit))+1)
	if err != nil {
		s.record(err)
		return out, ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var v StreamEntry
		if err = rows.Scan(&seq, &v.Value); err != nil {
			s.record(err)
			break
		}
		v.Key = strconv.FormatInt(seq, 10)
		out = append(out, v)
	}
	s.record(rows.Err())
	if len(out) > pageLimit(limit) {
		out = out[:pageLimit(limit)]
		return out, out[len(out)-1].Key
	}
	return out, ""
}
func (s *sqliteSnapshot) ChangeLog(after string, limit int) ([]ChangeLogEntry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ChangeLogEntry{}
	if !s.ready() {
		return out, ""
	}
	n, err := cursor(after)
	if err != nil {
		s.record(err)
		return out, ""
	}
	rows, err := s.tx.Query("SELECT sequence,collection,id,value,deleted FROM change_log WHERE sequence>? ORDER BY sequence LIMIT ?", n, int64(pageLimit(limit))+1)
	if err != nil {
		s.record(err)
		return out, ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var v ChangeLogEntry
		if err = rows.Scan(&seq, &v.Collection, &v.ID, &v.Value, &v.Delete); err != nil {
			s.record(err)
			break
		}
		v.Sequence = strconv.FormatInt(seq, 10)
		out = append(out, v)
	}
	s.record(rows.Err())
	if len(out) > pageLimit(limit) {
		out = out[:pageLimit(limit)]
		return out, out[len(out)-1].Sequence
	}
	return out, ""
}
