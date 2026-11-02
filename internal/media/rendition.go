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
	file *os.File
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
	if in.Path.RenditionId != "original" {
		return apihttp.Rendition{}, apicore.NotFound()
	}
	var done <-chan struct{}
	if in.Query != nil && in.Query.Lease != nil {
		grant, e := s.VerifyLease(ctx, *in.Query.Lease, req)
		if e != nil {
			return apihttp.Rendition{}, e
		}
		done = grant.Done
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
	return apihttp.Rendition{Content: seekable{contextReader{ctx, f, done}, f}, ETag: `"` + a.Sha256 + `"`, ModTime: mtime, ContentType: a.ContentType, Close: f.Close}, nil
}
