package uploadservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// BlobStore keeps private staging references separate from committed hashes.
// Append must copy exactly length bytes, reject extra data and synchronise storage.
// Promote must be durable and retryable after the staging reference has disappeared.
type BlobStore interface {
	Create(context.Context) (string, error)
	Append(context.Context, string, int64, io.Reader, int64) error
	Truncate(context.Context, string, int64) error
	OpenStaging(context.Context, string) (io.ReadSeekCloser, error)
	Promote(context.Context, string, string) error
	RemoveStaging(context.Context, string) error
	ListStaging(context.Context) ([]string, error)
	OpenBlob(context.Context, string) (io.ReadSeekCloser, error)
	StatBlob(context.Context, string) (os.FileInfo, error)
	BlobPath(context.Context, string) (string, error)
}

type FileBlobStore struct {
	root     string
	locksMu  sync.Mutex
	locks    map[string]*blobLock
	refLocks map[string]*blobLock
}
type blobLock struct {
	guard     chan struct{}
	operation chan struct{}
	users     int
}

func (s *FileBlobStore) withHashLock(ctx context.Context, hash string, guard bool, fn func() error) error {
	if !validHash(hash) {
		return errBlob
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.locksMu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*blobLock)
	}
	lock := s.locks[hash]
	if lock == nil {
		lock = &blobLock{guard: make(chan struct{}, 1), operation: make(chan struct{}, 1)}
		s.locks[hash] = lock
	}
	lock.users++
	s.locksMu.Unlock()
	defer func() {
		s.locksMu.Lock()
		defer s.locksMu.Unlock()
		lock.users--
		if lock.users == 0 {
			delete(s.locks, hash)
		}
	}()
	gate := lock.operation
	if guard {
		gate = lock.guard
	}
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

// withRefLock serialises operations on one staging reference. The per-hash
// locks cannot do this: Append and Truncate do not know the content hash, so
// without a per-reference lock a writer could modify the staging file between
// Promote's hash verification and its rename, publishing bytes under a hash
// they do not have (or corrupting an already promoted blob through an open
// descriptor).
func (s *FileBlobStore) withRefLock(ctx context.Context, ref string, fn func() error) error {
	if !safeRef(ref) {
		return errBlob
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.locksMu.Lock()
	if s.refLocks == nil {
		s.refLocks = make(map[string]*blobLock)
	}
	lock := s.refLocks[ref]
	if lock == nil {
		lock = &blobLock{guard: make(chan struct{}, 1), operation: make(chan struct{}, 1)}
		s.refLocks[ref] = lock
	}
	lock.users++
	s.locksMu.Unlock()
	defer func() {
		s.locksMu.Lock()
		defer s.locksMu.Unlock()
		lock.users--
		if lock.users == 0 {
			delete(s.refLocks, ref)
		}
	}()
	select {
	case lock.operation <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-lock.operation }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

// WithBlobLock excludes Promote while a caller checks references and calls DeleteBlob.
// The callback may call DeleteBlob, but must not call Promote or WithBlobLock for
// this hash. All participants must share this store instance.
func (s *FileBlobStore) WithBlobLock(ctx context.Context, hash string, fn func() error) error {
	return s.withHashLock(ctx, hash, true, fn)
}

// DeleteBlob synchronises the directory even on a repeated deletion, allowing
// callers to retry a failed directory sync without needing the file to exist.
func (s *FileBlobStore) DeleteBlob(ctx context.Context, hash string) error {
	return s.withHashLock(ctx, hash, false, func() error {
		path, err := s.blob(hash)
		if err != nil {
			return err
		}
		err = os.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return blobError(err)
		}
		if _, err = os.Stat(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return blobError(err)
		}
		return syncDir(filepath.Dir(path))
	})
}

// ListBlobs returns only regular, content-addressed files in lexical hash order.
func (s *FileBlobStore) ListBlobs(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(s.root, "blobs"))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, blobError(err)
	}
	hashes := []string{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.Type().IsRegular() && validHash(entry.Name()) {
			hashes = append(hashes, entry.Name())
		}
	}
	return hashes, nil
}

func NewFileBlobStore(root string) *FileBlobStore { return &FileBlobStore{root: root} }

var errBlob = errors.New("blob operation failed")
var errLongBody = errors.New("upload body exceeds declared length")
var errShortBody = errors.New("upload body is shorter than declared length")

func blobError(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, syscall.ENOSPC) {
		return syscall.ENOSPC
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) || errors.Is(e, errLongBody) || errors.Is(e, errShortBody) {
		return e
	}
	return errBlob
}

func safeRef(s string) bool {
	return len(s) > 0 && s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00")
}
func validHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func syncDir(p string) error {
	f, e := os.Open(p)
	if e != nil {
		return blobError(e)
	}
	defer f.Close()
	return blobError(f.Sync())
}
func (s *FileBlobStore) dirs() error {
	for _, p := range []string{s.root, filepath.Join(s.root, "staging"), filepath.Join(s.root, "blobs")} {
		if e := os.MkdirAll(p, 0700); e != nil {
			return blobError(e)
		}
		if e := os.Chmod(p, 0700); e != nil {
			return blobError(e)
		}
	}
	if e := syncDir(s.root); e != nil {
		return blobError(e)
	}
	return syncDir(filepath.Dir(s.root))
}
func (s *FileBlobStore) staging(ref string) (string, error) {
	if !safeRef(ref) {
		return "", errBlob
	}
	return filepath.Join(s.root, "staging", ref), nil
}
func (s *FileBlobStore) blob(hash string) (string, error) {
	if !validHash(hash) {
		return "", errBlob
	}
	return filepath.Join(s.root, "blobs", hash), nil
}
func (s *FileBlobStore) Create(ctx context.Context) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if e := s.dirs(); e != nil {
		return "", blobError(e)
	}
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		return "", blobError(e)
	}
	ref := hex.EncodeToString(b)
	p, _ := s.staging(ref)
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return "", blobError(e)
	}
	e = f.Sync()
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = syncDir(filepath.Dir(p))
	}
	if e != nil {
		return "", blobError(e)
	}
	return ref, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}
func (s *FileBlobStore) Append(ctx context.Context, ref string, off int64, r io.Reader, n int64) error {
	return s.withRefLock(ctx, ref, func() error { return s.append(ctx, ref, off, r, n) })
}
func (s *FileBlobStore) append(ctx context.Context, ref string, off int64, r io.Reader, n int64) error {
	p, e := s.staging(ref)
	if e != nil {
		return blobError(e)
	}
	f, e := os.OpenFile(p, os.O_RDWR, 0600)
	if e != nil {
		return blobError(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Size() != off {
		return errBlob
	}
	if _, e = f.Seek(off, io.SeekStart); e != nil {
		return errBlob
	}
	_, e = io.CopyN(f, contextReader{ctx, r}, n)
	if e == nil {
		var b [1]byte
		var count int
		count, e = io.ReadFull(contextReader{ctx, r}, b[:])
		if count != 0 {
			e = errLongBody
		} else if e == io.EOF {
			e = nil
		}
	}
	if e == io.EOF || e == io.ErrUnexpectedEOF {
		e = errShortBody
	}
	if e != nil {
		_ = f.Truncate(off)
		_ = f.Sync()
		return blobError(e)
	}
	if e = f.Sync(); e == nil {
		e = syncDir(filepath.Dir(p))
	}
	return blobError(e)
}
func (s *FileBlobStore) Truncate(ctx context.Context, ref string, n int64) error {
	return s.withRefLock(ctx, ref, func() error { return s.truncate(ctx, ref, n) })
}
func (s *FileBlobStore) truncate(ctx context.Context, ref string, n int64) error {
	if e := ctx.Err(); e != nil {
		return blobError(e)
	}
	p, e := s.staging(ref)
	if e != nil {
		return blobError(e)
	}
	f, e := os.OpenFile(p, os.O_RDWR, 0600)
	if e != nil {
		return blobError(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Size() < n {
		return errBlob
	}
	if e = f.Truncate(n); e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = syncDir(filepath.Dir(p))
	}
	return blobError(e)
}
func (s *FileBlobStore) OpenStaging(ctx context.Context, ref string) (io.ReadSeekCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p, e := s.staging(ref)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, errBlob
	}
	return f, nil
}
func (s *FileBlobStore) RemoveStaging(ctx context.Context, ref string) error {
	return s.withRefLock(ctx, ref, func() error { return s.removeStaging(ctx, ref) })
}
func (s *FileBlobStore) removeStaging(ctx context.Context, ref string) error {
	if e := ctx.Err(); e != nil {
		return blobError(e)
	}
	p, e := s.staging(ref)
	if e != nil {
		return blobError(e)
	}
	if e = os.Remove(p); errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return errBlob
	}
	if e = syncDir(filepath.Dir(p)); e != nil {
		return errBlob
	}
	return nil
}
func (s *FileBlobStore) Promote(ctx context.Context, ref, hash string) error {
	return s.WithBlobLock(ctx, hash, func() error {
		return s.withHashLock(ctx, hash, false, func() error {
			// The reference lock is held across verification and the rename,
			// so no Append or Truncate can change the bytes in between.
			return s.withRefLock(ctx, ref, func() error { return s.promote(ctx, ref, hash) })
		})
	})
}
func (s *FileBlobStore) promote(ctx context.Context, ref, hash string) error {
	if e := ctx.Err(); e != nil {
		return blobError(e)
	}
	p, e := s.staging(ref)
	if e != nil {
		return blobError(e)
	}
	dest, e := s.blob(hash)
	if e != nil {
		return blobError(e)
	}
	if e = s.dirs(); e != nil {
		return errBlob
	}
	if f, e := os.Open(dest); e == nil {
		h := sha256.New()
		_, e = io.Copy(h, contextReader{ctx, f})
		f.Close()
		if e != nil {
			return blobError(e)
		}
		if hex.EncodeToString(h.Sum(nil)) != hash {
			return errBlob
		}
		if e = syncDir(filepath.Dir(dest)); e != nil {
			return errBlob
		}
		return s.removeStaging(ctx, ref)
	} else if !errors.Is(e, os.ErrNotExist) {
		// A destination that exists but cannot be opened (permissions, a
		// directory, a dangling link) must not be silently replaced by the
		// rename below: only a missing destination takes that path.
		return blobError(e)
	}
	f, e := os.Open(p)
	if e != nil {
		return errBlob
	}
	h := sha256.New()
	_, e = io.Copy(h, contextReader{ctx, f})
	if e == nil && hex.EncodeToString(h.Sum(nil)) != hash {
		e = errBlob
	}
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return errBlob
	}
	if e = os.Rename(p, dest); e != nil {
		return blobError(e)
	}
	if e = syncDir(filepath.Dir(dest)); e == nil {
		e = syncDir(filepath.Dir(p))
	}
	return blobError(e)
}
func (s *FileBlobStore) ListStaging(ctx context.Context) ([]string, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	entries, e := os.ReadDir(filepath.Join(s.root, "staging"))
	if errors.Is(e, os.ErrNotExist) {
		return []string{}, nil
	}
	if e != nil {
		return nil, errBlob
	}
	out := []string{}
	for _, v := range entries {
		out = append(out, v.Name())
	}
	return out, nil
}
func (s *FileBlobStore) OpenBlob(ctx context.Context, hash string) (io.ReadSeekCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p, e := s.blob(hash)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, errBlob
	}
	return f, nil
}
func (s *FileBlobStore) StatBlob(ctx context.Context, hash string) (os.FileInfo, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	p, e := s.blob(hash)
	if e != nil {
		return nil, e
	}
	st, e := os.Stat(p)
	if e != nil {
		return nil, errBlob
	}
	return st, nil
}
func (s *FileBlobStore) BlobPath(ctx context.Context, hash string) (string, error) {
	if _, e := s.StatBlob(ctx, hash); e != nil {
		return "", e
	}
	return s.blob(hash)
}
