package syncprotocol

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"

	api "ux-music-sidecar/api/generated/go"
)

// SnapshotSpool stores bounded pages and a durable cursor key beneath its private root.
// Implementations must publish metadata only after every page is durable.
type SnapshotSpool interface {
	Key(context.Context) ([]byte, error)
	Begin(context.Context, string) (SnapshotWriter, error)
	Metadata(context.Context, string) (SnapshotMetadata, error)
	OpenPage(context.Context, string, int) (io.ReadCloser, error)
	IDs(context.Context) ([]string, error)
	Bytes(context.Context) (int64, error)
	Delete(context.Context, string) error
}
type SnapshotWriter interface {
	WritePage(context.Context, []api.SyncEntity) (int64, error)
	Seal(context.Context, SnapshotMetadata) error
}
type SnapshotMetadata struct {
	Snapshot  api.SyncSnapshot `json:"snapshot"`
	Subject   string           `json:"subject"`
	Revision  string           `json:"revision"`
	Sequence  string           `json:"sequence"`
	PageCount int              `json:"pageCount"`
}
type fileSpool struct {
	root string
	mu   sync.Mutex
}
type fileWriter struct {
	spool *fileSpool
	id    string
	page  int
}

var spoolID = regexp.MustCompile(`^snp_[0-9a-f]{48}$`)

func NewFileSnapshotSpool(root string) (SnapshotSpool, error) {
	if root == "" {
		return nil, errors.New("missing spool root")
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, failure(e)
	}
	if e := os.Chmod(root, 0700); e != nil {
		return nil, failure(e)
	}
	return &fileSpool{root: root}, nil
}
func (f *fileSpool) path(id string) (string, error) {
	if !spoolID.MatchString(id) {
		return "", errors.New("invalid spool identity")
	}
	return filepath.Join(f.root, id), nil
}
func syncDirectory(path string) error {
	d, e := os.Open(path)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func writeFile(path string, v []byte) error {
	file, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = file.Write(v); e == nil {
		e = file.Sync()
	}
	closeErr := file.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		// The file was created exclusively; a partial leftover would make every
		// retry fail with EEXIST and wedge the key, page, or metadata forever.
		_ = os.Remove(path)
	}
	return e
}
func (f *fileSpool) Key(ctx context.Context) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p := filepath.Join(f.root, "cursor-key")
	b, e := os.ReadFile(p)
	if e == nil {
		if len(b) != 32 {
			return nil, errors.New("invalid spool key")
		}
		return b, nil
	}
	if !os.IsNotExist(e) {
		return nil, e
	}
	b = make([]byte, 32)
	if _, e = io.ReadFull(rand.Reader, b); e != nil {
		return nil, e
	}
	if e = writeFile(p, b); e != nil {
		return nil, e
	}
	return b, syncDirectory(f.root)
}
func (f *fileSpool) Begin(ctx context.Context, id string) (SnapshotWriter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p, e := f.path(id)
	if e != nil {
		return nil, e
	}
	if e = os.Mkdir(p, 0700); e != nil {
		return nil, e
	}
	if e = syncDirectory(f.root); e != nil {
		return nil, e
	}
	return &fileWriter{spool: f, id: id}, nil
}
func (w *fileWriter) WritePage(ctx context.Context, items []api.SyncEntity) (int64, error) {
	w.spool.mu.Lock()
	defer w.spool.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return 0, e
	}
	if len(items) > 200 {
		return 0, errors.New("page limit exceeded")
	}
	p, e := w.spool.path(w.id)
	if e != nil {
		return 0, e
	}
	b, e := json.Marshal(items)
	if e != nil {
		return 0, e
	}
	if e = writeFile(filepath.Join(p, fmt.Sprintf("page-%020d", w.page)), b); e != nil {
		return 0, e
	}
	w.page++
	return int64(len(b)), nil
}
func (w *fileWriter) Seal(ctx context.Context, m SnapshotMetadata) error {
	w.spool.mu.Lock()
	defer w.spool.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	p, e := w.spool.path(w.id)
	if e != nil {
		return e
	}
	if m.PageCount != w.page {
		return errors.New("page count mismatch")
	}
	// The spool contract publishes metadata only after every page is durable;
	// page contents are fsynced by writeFile, but their directory entries are
	// only guaranteed once the snapshot directory itself is synced.
	if e = syncDirectory(p); e != nil {
		return e
	}
	if e = writeFile(filepath.Join(p, "metadata"), encoded(m)); e != nil {
		return e
	}
	return syncDirectory(p)
}
func (f *fileSpool) Metadata(ctx context.Context, id string) (SnapshotMetadata, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var m SnapshotMetadata
	if e := ctx.Err(); e != nil {
		return m, e
	}
	p, e := f.path(id)
	if e != nil {
		return m, e
	}
	file, e := os.Open(filepath.Join(p, "metadata"))
	if e != nil {
		return m, e
	}
	defer file.Close()
	e = json.NewDecoder(file).Decode(&m)
	return m, e
}
func (f *fileSpool) OpenPage(ctx context.Context, id string, page int) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p, e := f.path(id)
	if e != nil {
		return nil, e
	}
	if page < 0 {
		return nil, errors.New("invalid page")
	}
	return os.Open(filepath.Join(p, fmt.Sprintf("page-%020d", page)))
}
func (f *fileSpool) IDs(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	es, e := os.ReadDir(f.root)
	if e != nil {
		return nil, e
	}
	ids := []string{}
	for _, v := range es {
		if v.IsDir() && spoolID.MatchString(v.Name()) {
			ids = append(ids, v.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}
func (f *fileSpool) Bytes(ctx context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var size int64
	e := filepath.WalkDir(f.root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if !d.IsDir() {
			i, e := d.Info()
			if e != nil {
				return e
			}
			size += i.Size()
		}
		return nil
	})
	return size, e
}
func (f *fileSpool) Delete(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	p, e := f.path(id)
	if e != nil {
		return e
	}
	if e = os.RemoveAll(p); e != nil {
		return e
	}
	return syncDirectory(f.root)
}
