package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) identify(ctx context.Context, path string, f *os.File) (api.Asset, time.Time, error) {
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	st, e := f.Stat()
	if e != nil {
		return api.Asset{}, time.Time{}, e
	}
	if !st.Mode().IsRegular() {
		return api.Asset{}, time.Time{}, apicore.NotFound()
	}
	if cached, ok := s.files[path]; ok && cached.size == st.Size() && cached.mtime.Equal(st.ModTime()) {
		return cached.asset, st.ModTime(), nil
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return api.Asset{}, time.Time{}, e
	}
	hash := sha256.New()
	if _, e = io.Copy(hash, contextReader{ctx: ctx, reader: f}); e != nil {
		return api.Asset{}, time.Time{}, e
	}
	after, e := f.Stat()
	if e != nil {
		return api.Asset{}, time.Time{}, e
	}
	if st.Size() != after.Size() || !st.ModTime().Equal(after.ModTime()) {
		return api.Asset{}, time.Time{}, apicore.NotFound()
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	a := api.Asset{AssetId: "ast_" + digest[:32], Sha256: digest, ByteSize: strconv.FormatInt(st.Size(), 10), ContentType: contentType(path)}
	if e = s.registerAsset(ctx, a); e != nil {
		return api.Asset{}, time.Time{}, e
	}
	s.files[path] = cachedFile{st.Size(), st.ModTime(), a}
	s.paths[a.AssetId] = path
	return a, st.ModTime(), nil
}
func (s *Service) registerAsset(ctx context.Context, a api.Asset) error {
	for {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return e
		}
		_, ok := snap.Get(storage.Assets, a.AssetId)
		revision := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return e
		}
		if ok {
			return nil
		}
		b, e := json.Marshal(a)
		if e != nil {
			return e
		}
		_, e = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.Assets, ID: a.AssetId, Value: b}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return e
	}
}
func (s *Service) assetPath(ctx context.Context, id string) (string, error) {
	var asset api.Asset
	if e := s.get(ctx, storage.Assets, id, &asset); e != nil {
		return "", e
	}
	// Locators index audio files only. Walking them cannot find an image, and it would
	// hash the whole library before answering not_found.
	if strings.HasPrefix(asset.ContentType, "image/") {
		return "", apicore.NotFound()
	}
	s.filesMu.Lock()
	path := s.paths[id]
	s.filesMu.Unlock()
	if path != "" {
		return path, nil
	}
	// No persistent track-to-asset index: rebuild from locators after a restart.
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return "", e
	}
	var locators []api.FileLocator
	after := ""
	for {
		rows, next := snap.List(storage.FileLocators, repository.ListOptions{After: after, Limit: 256})
		for _, row := range rows {
			var l api.FileLocator
			if e = json.Unmarshal(row.Value, &l); e != nil {
				snap.Close()
				return "", e
			}
			locators = append(locators, l)
		}
		if next == "" {
			break
		}
		after = next
	}
	e = snap.Err()
	snap.Close()
	if e != nil {
		return "", e
	}
	for _, l := range locators {
		f, e := os.Open(l.Path)
		if e != nil {
			continue
		}
		a, _, e := s.identify(ctx, l.Path, f)
		f.Close()
		if e != nil {
			// A locator that cannot identify (a non-regular file, or one that
			// changed while being hashed) says nothing about the others.
			var apiErr *apicore.APIError
			if errors.As(e, &apiErr) && apiErr.Code == "not_found" {
				continue
			}
			return "", e
		}
		if a.AssetId == id {
			return l.Path, nil
		}
	}
	return "", apicore.NotFound()
}

// server/app_remote_stream.go serves AAC and server/app_sync_assets.go serves
// MP3 as audio/mpeg. Neither contains an extension table; originals use this
// explicit table rather than the host-dependent MIME database.
func contentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "audio/mpeg"
	case ".flac":
		return "audio/flac"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".aif", ".aiff":
		return "audio/aiff"
	default:
		return "application/octet-stream"
	}
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
	done   <-chan struct{}
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	select {
	case <-r.done:
		return 0, apicore.CredentialExpired()
	default:
	}
	return r.reader.Read(b)
}

type seekable struct {
	contextReader
	file io.ReadSeeker
}

func (r seekable) Seek(offset int64, whence int) (int64, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.file.Seek(offset, whence)
}
func (s *Service) ByteSource() apihttp.ByteSource       { return s }
func (s *Service) LeaseVerifier() apihttp.LeaseVerifier { return s }
func decodePath(req *apicore.Request) (api.ReadMediaRequest, error) {
	if req.OperationID != "readMedia" && req.OperationID != "inspectMedia" {
		return api.ReadMediaRequest{}, apicore.PermissionDenied()
	}
	var in api.ReadMediaRequest
	if e := json.Unmarshal(req.Input, &in); e != nil {
		return in, apicore.InvalidRequest()
	}
	return in, nil
}
func (s *Service) Open(ctx context.Context, req *apicore.Request) (apihttp.Rendition, error) {
	in, e := decodePath(req)
	if e != nil {
		return apihttp.Rendition{}, e
	}
	var done <-chan struct{}
	if in.Query != nil && in.Query.Lease != nil {
		grant, e := s.VerifyLease(ctx, *in.Query.Lease, req)
		if e != nil {
			return apihttp.Rendition{}, e
		}
		done = grant.Done
	}
	if in.Path.RenditionId != "original" {
		if s.options.Transcoder == nil {
			return apihttp.Rendition{}, apicore.NotFound()
		}
		var source api.Asset
		if e := s.get(ctx, storage.Assets, in.Path.Id, &source); e != nil {
			return apihttp.Rendition{}, e
		}
		a, e := s.options.Transcoder.Cached(ctx, source, in.Path.RenditionId)
		if e != nil {
			return apihttp.Rendition{}, e
		}
		f, e := s.options.Transcoder.Open(ctx, source, in.Path.RenditionId)
		if e != nil {
			return apihttp.Rendition{}, e
		}
		return s.rendition(ctx, a, f, time.Time{}, done), nil
	}
	if a, f, mtime, err := s.openBlobAsset(ctx, in.Path.Id); err == nil {
		return s.rendition(ctx, a, f, mtime, done), nil
	}
	path, e := s.assetPath(ctx, in.Path.Id)
	if e != nil {
		return apihttp.Rendition{}, e
	}
	f, e := os.Open(path)
	if e != nil {
		return apihttp.Rendition{}, apicore.NotFound()
	}
	a, mtime, e := s.identify(ctx, path, f)
	if e != nil {
		f.Close()
		return apihttp.Rendition{}, e
	}
	if a.AssetId != in.Path.Id {
		f.Close()
		return apihttp.Rendition{}, apicore.NotFound()
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		return apihttp.Rendition{}, e
	}
	return s.rendition(ctx, a, f, mtime, done), nil
}

func (s *Service) openBlobAsset(ctx context.Context, id string) (api.Asset, io.ReadSeekCloser, time.Time, error) {
	var a api.Asset
	if err := s.get(ctx, storage.Assets, id, &a); err != nil {
		return a, nil, time.Time{}, err
	}
	if f, mtime, err := s.openStoredBlob(ctx, id, a); err == nil {
		return a, f, mtime, nil
	}
	f, mtime, err := s.openLegacyArtwork(ctx, a)
	return a, f, mtime, err
}

// openStoredBlob opens an asset original held in the blob store.
func (s *Service) openStoredBlob(ctx context.Context, id string, a api.Asset) (io.ReadSeekCloser, time.Time, error) {
	if s.options.Blobs == nil {
		return nil, time.Time{}, apicore.NotFound()
	}
	var entry api.CacheEntryRecord
	if err := s.get(ctx, storage.CacheEntries, id, &entry); err == nil {
		if entry.State != "ready" {
			return nil, time.Time{}, apicore.NotFound()
		}
	} else {
		var apiErr *apicore.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "not_found" {
			return nil, time.Time{}, err
		}
	}
	st, err := s.options.Blobs.StatBlob(ctx, a.Sha256)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !st.Mode().IsRegular() || a.AssetId != id || strconv.FormatInt(st.Size(), 10) != a.ByteSize {
		return nil, time.Time{}, apicore.NotFound()
	}
	f, err := s.options.Blobs.OpenBlob(ctx, a.Sha256)
	return f, st.ModTime(), err
}

// openLegacyArtwork serves a migrated artwork original. The migration does not copy artwork
// bytes into the blob store; it records the legacy Artworks/ file as an artworkFile mapping,
// which is the only route to those bytes. The file is served only when its size and SHA-256
// match the asset, so a changed or wrong file is never returned.
func (s *Service) openLegacyArtwork(ctx context.Context, a api.Asset) (io.ReadSeekCloser, time.Time, error) {
	if s.options.LegacyDir == "" {
		return nil, time.Time{}, apicore.NotFound()
	}
	rel, err := s.legacyArtworkPath(ctx, a.AssetId)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !strings.HasPrefix(rel, "Artworks/") || !filepath.IsLocal(rel) {
		return nil, time.Time{}, apicore.NotFound()
	}
	f, err := os.Open(filepath.Join(s.options.LegacyDir, rel))
	if err != nil {
		return nil, time.Time{}, apicore.NotFound()
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || strconv.FormatInt(st.Size(), 10) != a.ByteSize {
		f.Close()
		return nil, time.Time{}, apicore.NotFound()
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, contextReader{ctx: ctx, reader: f}); err != nil {
		f.Close()
		return nil, time.Time{}, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != a.Sha256 {
		f.Close()
		return nil, time.Time{}, apicore.NotFound()
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, time.Time{}, err
	}
	return f, st.ModTime(), nil
}

// legacyArtworkPath returns the legacy-relative file that a migration mapped to an asset.
func (s *Service) legacyArtworkPath(ctx context.Context, assetID string) (string, error) {
	snap, err := s.options.Repository.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	defer snap.Close()
	var migrations []string
	for after := ""; ; {
		rows, next := snap.List(storage.Migrations, repository.ListOptions{After: after})
		for _, row := range rows {
			var m api.MigrationCommit
			if err = json.Unmarshal(row.Value, &m); err != nil {
				return "", err
			}
			migrations = append(migrations, string(m.MigrationId))
		}
		if next == "" {
			break
		}
		after = next
	}
	if err = snap.Err(); err != nil {
		return "", err
	}
	for _, migrationID := range migrations {
		b, ok := snap.Get(storage.MigrationIDMappings, migrationID+"/artworkFile:"+assetID)
		if !ok {
			continue
		}
		var mapping api.MigrationIdMapping
		if err = json.Unmarshal(b, &mapping); err != nil {
			return "", err
		}
		return mapping.NewId, nil
	}
	return "", apicore.NotFound()
}

type localRead struct {
	io.ReadSeeker
	mu           sync.Mutex
	read, failed bool
}

func (r *localRead) Read(b []byte) (int, error) {
	n, err := r.ReadSeeker.Read(b)
	r.mu.Lock()
	r.read = r.read || n > 0 || err == io.EOF
	r.failed = r.failed || (err != nil && err != io.EOF)
	r.mu.Unlock()
	return n, err
}
func (s *Service) rendition(ctx context.Context, a api.Asset, f io.ReadSeekCloser, mtime time.Time, done <-chan struct{}) apihttp.Rendition {
	content := &localRead{ReadSeeker: seekable{contextReader{ctx, f, done}, f}}
	var once sync.Once
	var closeErr error
	close := func() error {
		once.Do(func() {
			closeErr = f.Close()
			content.mu.Lock()
			success := content.read && !content.failed && closeErr == nil && ctx.Err() == nil
			content.mu.Unlock()
			if success && s.options.OnLocalRead != nil {
				callback := s.options.OnLocalRead
				go func() {
					defer func() { _ = recover() }()
					callback(context.WithoutCancel(ctx), a.AssetId)
				}()
			}
		})
		return closeErr
	}
	return apihttp.Rendition{Content: content, ETag: `"` + a.Sha256 + `"`, ModTime: mtime, ContentType: a.ContentType, Close: close}
}

// ContentType uses the same stable MIME mapping for local media and sync push.
func ContentType(path string) string { return contentType(path) }
