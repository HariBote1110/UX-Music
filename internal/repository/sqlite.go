package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type sqliteRepository struct {
	db                *sql.DB
	writeMu           sync.Mutex
	options           Options
	subscribers       subscribers
	closed, uncertain bool
}

func OpenSQLite(directory string, options Options) (Repository, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(directory, "repository.sqlite"))
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	q := url.Values{}
	for _, p := range []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)", "fullfsync(ON)", "foreign_keys(ON)"} {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	fail := func(err error) (Repository, error) { db.Close(); return nil, err }
	var mode string
	if err = db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return fail(err)
	}
	var synchronous int
	if err = db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		return fail(err)
	}
	if mode != "wal" || synchronous != 2 {
		return fail(fmt.Errorf("durability settings: journal=%s synchronous=%d", mode, synchronous))
	}
	_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
 INSERT OR IGNORE INTO meta VALUES ('revision',0);
 CREATE TABLE IF NOT EXISTS entities (collection TEXT NOT NULL, id TEXT NOT NULL, value BLOB NOT NULL, PRIMARY KEY(collection,id)) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS collection_revisions (collection TEXT PRIMARY KEY, revision INTEGER NOT NULL) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS receipts (key TEXT PRIMARY KEY, response BLOB NOT NULL, expires_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS outbox (id TEXT PRIMARY KEY, value BLOB NOT NULL, delivered INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS jobs (id TEXT PRIMARY KEY, value BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS streams (stream TEXT NOT NULL, sequence INTEGER NOT NULL, value BLOB NOT NULL, PRIMARY KEY(stream,sequence)) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS change_log (sequence INTEGER PRIMARY KEY, collection TEXT NOT NULL, id TEXT NOT NULL, value BLOB NOT NULL, deleted INTEGER NOT NULL);
 `)
	if err != nil {
		return fail(err)
	}
	return &sqliteRepository{db: db, options: options}, nil
}
func (r *sqliteRepository) Subscribe(fn func(CommitResult)) func() { return r.subscribers.add(fn) }
func (r *sqliteRepository) Close() error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	return r.db.Close()
}
func (r *sqliteRepository) Snapshot(ctx context.Context) (Snapshot, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	var rev int64
	if err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='revision'").Scan(&rev); err != nil {
		tx.Rollback()
		return nil, err
	}
	return &sqliteSnapshot{tx: tx, revision: strconv.FormatInt(rev, 10), at: time.Now()}, nil
}
func (r *sqliteRepository) Commit(ctx context.Context, req CommitRequest) (CommitResult, error) {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	if r.closed {
		return CommitResult{}, ErrClosed
	}
	if r.uncertain {
		return CommitResult{}, ErrRecoveryRequired
	}
	if err := ctx.Err(); err != nil {
		return CommitResult{}, err
	}
	if err := r.options.hit(BeforeTransaction); err != nil {
		return CommitResult{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return CommitResult{}, err
	}
	defer tx.Rollback()
	// Acquire the SQLite writer before reading the revision, including other handles.
	if _, err = tx.ExecContext(ctx, "UPDATE meta SET value=value WHERE key='revision'"); err != nil {
		return CommitResult{}, err
	}
	var rev int64
	if err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='revision'").Scan(&rev); err != nil {
		return CommitResult{}, err
	}
	if req.ExpectedRevision != "" && req.ExpectedRevision != strconv.FormatInt(rev, 10) {
		return CommitResult{Revision: strconv.FormatInt(rev, 10)}, &RevisionConflictError{strconv.FormatInt(rev, 10)}
	}
	if rev == math.MaxInt64 {
		return CommitResult{}, errors.New("revision exhausted")
	}
	execRows := func(query string, n int, args func(int) []any) error {
		if n == 0 {
			return nil
		}
		stmt, err := tx.PrepareContext(ctx, query)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := 0; i < n; i++ {
			if _, err = stmt.ExecContext(ctx, args(i)...); err != nil {
				return err
			}
		}
		return nil
	}
	// A single prepared upsert and delete preserve request order without preparing per entity.
	if len(req.Entities) > 0 {
		upsert, e := tx.PrepareContext(ctx, "INSERT INTO entities VALUES(?,?,?) ON CONFLICT(collection,id) DO UPDATE SET value=excluded.value")
		if e != nil {
			return CommitResult{}, e
		}
		defer upsert.Close()
		del, e := tx.PrepareContext(ctx, "DELETE FROM entities WHERE collection=? AND id=?")
		if e != nil {
			return CommitResult{}, e
		}
		defer del.Close()
		for _, v := range req.Entities {
			if v.Delete {
				_, err = del.ExecContext(ctx, v.Collection, v.ID)
			} else {
				_, err = upsert.ExecContext(ctx, v.Collection, v.ID, nonNil(v.Value))
			}
			if err != nil {
				return CommitResult{}, err
			}
		}
	}
	// Record the new revision against every collection this commit wrote, so that
	// readers can scope cursors to the collections they actually depend on.
	written := []string{}
	seen := map[string]bool{}
	for _, v := range req.Entities {
		if !seen[v.Collection] {
			seen[v.Collection] = true
			written = append(written, v.Collection)
		}
	}
	err = execRows("INSERT INTO collection_revisions VALUES(?,?) ON CONFLICT(collection) DO UPDATE SET revision=excluded.revision", len(written), func(i int) []any { return []any{written[i], rev + 1} })
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterEntities); err != nil {
		return CommitResult{}, err
	}
	err = execRows("INSERT INTO change_log(collection,id,value,deleted) VALUES(?,?,?,?)", len(req.ChangeLog), func(i int) []any { v := req.ChangeLog[i]; return []any{v.Collection, v.ID, nonNil(v.Value), v.Delete} })
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterChangeLog); err != nil {
		return CommitResult{}, err
	}
	err = execRows("INSERT INTO receipts VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET response=excluded.response,expires_at=excluded.expires_at", len(req.Receipts), func(i int) []any {
		v := req.Receipts[i]
		return []any{v.Key, nonNil(v.Response), v.ExpiresAt.Format(time.RFC3339Nano)}
	})
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterReceipts); err != nil {
		return CommitResult{}, err
	}
	err = execRows("INSERT INTO outbox VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value,delivered=excluded.delivered", len(req.Outbox), func(i int) []any { v := req.Outbox[i]; return []any{v.ID, nonNil(v.Value), v.Delivered} })
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterOutbox); err != nil {
		return CommitResult{}, err
	}
	err = execRows("INSERT INTO jobs VALUES(?,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value", len(req.Jobs), func(i int) []any { v := req.Jobs[i]; return []any{v.ID, nonNil(v.Value)} })
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterJobs); err != nil {
		return CommitResult{}, err
	}
	sequences := map[string]int64{}
	for _, v := range req.Appends {
		if _, ok := sequences[v.Stream]; !ok {
			var seq int64
			if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0) FROM streams WHERE stream=?", v.Stream).Scan(&seq); err != nil {
				return CommitResult{}, err
			}
			sequences[v.Stream] = seq
		}
	}
	err = execRows("INSERT INTO streams VALUES(?,?,?)", len(req.Appends), func(i int) []any {
		v := req.Appends[i]
		sequences[v.Stream]++
		return []any{v.Stream, sequences[v.Stream], nonNil(v.Value)}
	})
	if err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterAppends); err != nil {
		return CommitResult{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE meta SET value=? WHERE key='revision'", rev+1); err != nil {
		return CommitResult{}, err
	}
	if err = r.options.hit(BeforeCommit); err != nil {
		return CommitResult{}, err
	}
	if err = tx.Commit(); err != nil {
		r.uncertain = true
		return CommitResult{}, err
	}
	if err = r.options.hit(AfterCommit); err != nil {
		r.uncertain = true
		return CommitResult{}, err
	}
	result := CommitResult{Revision: strconv.FormatInt(rev+1, 10)}
	r.subscribers.publish(result)
	return result, nil
}
func nonNil(v []byte) []byte {
	if v == nil {
		return []byte{}
	}
	return v
}
