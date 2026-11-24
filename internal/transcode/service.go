// Package transcode builds immutable audio renditions shared by media and sync.
package transcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

// EncodeFunc must return only after the encoder has exited and been reaped.
type EncodeFunc func(context.Context, string, string, string) error
type OpenSource func(context.Context) (io.ReadSeekCloser, error)

// Provider is supplied by the runtime's repository wiring before services start.
type Provider interface{ Transcoder() *Service }
type Options struct {
	Clock      func() time.Time
	Repository repository.Repository
	Jobs       *jobs.Service
	Blobs      *uploadservice.FileBlobStore
	CacheDir   string
	FFmpegPath string
	Encode     EncodeFunc
	Notify     jobs.Notifier
	FreeSpace  func(context.Context) (int64, error)
	Guard      func(context.Context, func() error) error
}
type Result struct {
	Ready         *api.Asset
	JobID, Reason string
}
type entry struct {
	job    string
	reason string
	done   chan struct{}
}
type Service struct {
	o            Options
	mu           sync.Mutex
	active       map[string]*entry
	participants map[string]map[string]apicore.Principal
	slots        chan struct{}
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	closed       bool
}

const renditions = uploadservice.RenditionCollection

var errUnavailable = errors.New("transcoder unavailable")
var processSlots = make(chan struct{}, 2)

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.FFmpegPath == "" {
		o.FFmpegPath = "ffmpeg"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{o: o, active: map[string]*entry{}, participants: map[string]map[string]apicore.Principal{}, slots: processSlots, ctx: ctx, cancel: cancel}
}
func FromRepository(r repository.Repository) *Service {
	if p, ok := r.(Provider); ok {
		return p.Transcoder()
	}
	return nil
}
func supported(p string) bool {
	return p == "aac_128" || p == "aac_192" || p == "aac_256" || p == "aac_320" || p == "mp3_320"
}
func key(a api.Asset, p string) string { return a.Sha256 + "/" + p }
func raw(v any) []byte                 { b, _ := json.Marshal(v); return b }
func (s *Service) lookup(ctx context.Context, a api.Asset, p string) (api.Asset, error) {
	if !supported(p) {
		return api.Asset{}, apicore.NotFound()
	}
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		return api.Asset{}, e
	}
	defer snap.Close()
	b, ok := snap.Get(renditions, key(a, p))
	var out api.Asset
	if !ok || json.Unmarshal(b, &out) != nil {
		return out, apicore.NotFound()
	}
	b, ok = snap.Get(storage.CacheEntries, out.AssetId)
	var cache api.CacheEntryRecord
	if !ok || json.Unmarshal(b, &cache) != nil || cache.State != "ready" {
		return out, apicore.NotFound()
	}
	if e = snap.Err(); e != nil {
		return out, e
	}
	st, e := s.o.Blobs.StatBlob(ctx, out.Sha256)
	if e != nil || strconv.FormatInt(st.Size(), 10) != out.ByteSize {
		return out, apicore.NotFound()
	}
	return out, nil
}
func (s *Service) Cached(ctx context.Context, a api.Asset, p string) (api.Asset, error) {
	return s.lookup(ctx, a, p)
}
func (s *Service) Open(ctx context.Context, a api.Asset, p string) (io.ReadSeekCloser, error) {
	out, e := s.lookup(ctx, a, p)
	if e != nil {
		return nil, e
	}
	return s.o.Blobs.OpenBlob(ctx, out.Sha256)
}
func (s *Service) Resolve(ctx context.Context, owner apicore.Principal, a api.Asset, p string, open OpenSource) (Result, error) {
	if !supported(p) {
		return Result{Reason: "profile_not_accepted"}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Result{}, repository.ErrClosed
	}
	if out, e := s.lookup(ctx, a, p); e == nil {
		return Result{Ready: &out}, nil
	}
	k := key(a, p)
	if pending := s.active[k]; pending != nil {
		s.joinLocked(pending.job, owner)
		return Result{JobID: pending.job, Reason: pending.reason}, nil
	}
	if owner.Kind == apicore.Local && (owner.DeviceID == "" || owner.DeviceID == "local") {
		owner.DeviceID = "dev_local"
	}
	j, e := s.o.Jobs.Accept(ctx, jobs.AcceptRequest{OperationID: "downloadTracks", Owner: owner, Input: raw(map[string]any{"assetId": a.AssetId, "profile": p})})
	if e != nil {
		return Result{}, e
	}
	reason := ""
	if s.o.Encode == nil {
		if _, err := exec.LookPath(s.o.FFmpegPath); err != nil {
			reason = "transcoder_unavailable"
		}
	}
	s.joinLocked(j.JobId, owner)
	pending := &entry{job: j.JobId, reason: reason, done: make(chan struct{})}
	s.active[k] = pending
	s.wg.Add(1)
	e = s.o.Jobs.Start(j.JobId, runner{service: s, source: a, profile: p, open: open, pending: pending})
	if e != nil {
		s.wg.Done()
		delete(s.active, k)
		return Result{}, e
	}
	return Result{JobID: j.JobId, Reason: reason}, nil
}

// Ensure waits on the same job used by resolveMedia. The job is shared by
// every participant on the key, so one waiter leaving (its own context
// cancelled) does not cancel it: the remaining waiters still need the
// rendition, and a finished one is cached for the next caller.
func (s *Service) Ensure(ctx context.Context, owner apicore.Principal, a api.Asset, p string, open OpenSource) (api.Asset, error) {
	r, e := s.Resolve(ctx, owner, a, p, open)
	if e != nil {
		return api.Asset{}, e
	}
	if r.Ready != nil {
		return *r.Ready, nil
	}
	if r.Reason != "" {
		return api.Asset{}, apicore.MediaFormatUnavailable()
	}
	s.mu.Lock()
	pending := s.active[key(a, p)]
	s.mu.Unlock()
	if pending == nil {
		return s.lookup(ctx, a, p)
	}
	select {
	case <-ctx.Done():
		return api.Asset{}, ctx.Err()
	case <-pending.done:
	}
	return s.lookup(ctx, a, p)
}
func (s *Service) Close() { s.mu.Lock(); s.closed = true; s.cancel(); s.mu.Unlock(); s.wg.Wait() }

type runner struct {
	service *Service
	source  api.Asset
	profile string
	open    OpenSource
	pending *entry
}

func (r runner) Run(jobCtx context.Context, h jobs.JobHandle) (err error) {
	s := r.service
	ctx, cancel := context.WithCancel(jobCtx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	defer cancel()
	defer func() {
		s.mu.Lock()
		if err == nil {
			delete(s.active, key(r.source, r.profile))
		} else {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				delete(s.active, key(r.source, r.profile))
			} else {
				r.pending.reason = "transcode_failed"
				if errors.Is(err, errUnavailable) {
					r.pending.reason = "transcoder_unavailable"
				}
			}
		}
		s.mu.Unlock()
		close(r.pending.done)
		s.wg.Done()
	}()
	progress := func(rev, stage string) error {
		var p api.JobProgressPayload
		p.FromDownloadProgress(api.DownloadProgress{Kind: "downloadProgress", JobId: r.pending.job, Stage: api.DownloadProgressStage(stage), ItemsDone: 0})
		return h.ReportProgress(ctx, rev, p)
	}
	if err = progress("1", "preparing"); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.o.Encode == nil {
		if _, err = exec.LookPath(s.o.FFmpegPath); err != nil {
			return errors.Join(errUnavailable, err)
		}
	}
	if err = os.MkdirAll(s.o.CacheDir, 0700); err != nil {
		return err
	}
	input, err := os.CreateTemp(s.o.CacheDir, "source-*")
	if err != nil {
		return err
	}
	defer os.Remove(input.Name())
	src, err := r.open(ctx)
	if err != nil {
		input.Close()
		return err
	}
	sourceHash := sha256.New()
	sourceSize, err := io.Copy(io.MultiWriter(input, sourceHash), &contextReader{ctx, src})
	src.Close()
	closeErr := input.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if hex.EncodeToString(sourceHash.Sum(nil)) != r.source.Sha256 || strconv.FormatInt(sourceSize, 10) != r.source.ByteSize {
		return apicore.PreconditionFailed()
	}
	f, err := os.CreateTemp(s.o.CacheDir, "rendition-*.m4a")
	if err != nil {
		return err
	}
	temp := f.Name()
	f.Close()
	defer os.Remove(temp)
	encode := s.o.Encode
	if encode == nil {
		encode = s.encode
	}
	if err = progress("2", "transferring"); err != nil {
		return err
	}
	if err = encode(ctx, input.Name(), temp, r.profile); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	f, err = os.Open(temp)
	if err != nil {
		return err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, &contextReader{ctx, f})
	f.Close()
	if err != nil {
		return err
	}
	if n == 0 {
		return apicore.MediaFormatUnavailable()
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	out := api.Asset{AssetId: "ast_" + digest[:32], Sha256: digest, ByteSize: strconv.FormatInt(n, 10), ContentType: "audio/mp4"}
	if r.profile == "mp3_320" {
		out.ContentType = "audio/mpeg"
	}
	if err = progress("3", "committing"); err != nil {
		return err
	}
	publish := func() error { return s.publish(ctx, r.pending.job, r.source, r.profile, temp, out) }
	if s.o.Guard != nil {
		err = s.o.Guard(ctx, publish)
	} else {
		err = publish()
	}
	return err
}
func (s *Service) encode(ctx context.Context, in, out, p string) error {
	if p == "mp3_320" {
		return exec.CommandContext(ctx, s.o.FFmpegPath, "-nostdin", "-y", "-i", in, "-vn", "-c:a", "libmp3lame", "-b:a", "320k", "-ar", "44100", "-ac", "2", "-f", "mp3", out).Run()
	}
	return exec.CommandContext(ctx, s.o.FFmpegPath, "-nostdin", "-y", "-i", in, "-vn", "-c:a", "aac", "-profile:a", "aac_low", "-b:a", p[4:]+"k", "-ar", "44100", "-ac", "2", "-movflags", "+faststart", "-f", "ipod", out).Run()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}
func (s *Service) publish(ctx context.Context, id string, source api.Asset, p, temp string, out api.Asset) error {
	// The output is renamed before the durable ready entry and successful job are
	// committed together. Cancellation wins via the repository revision check.
	ref, e := s.o.Blobs.Create(ctx)
	if e != nil {
		return e
	}
	defer s.o.Blobs.RemoveStaging(context.Background(), ref)
	f, e := os.Open(temp)
	if e != nil {
		return e
	}
	size, _ := strconv.ParseInt(out.ByteSize, 10, 64)
	e = s.o.Blobs.Append(ctx, ref, 0, f, size)
	f.Close()
	if e != nil {
		return e
	}
	if e = s.o.Blobs.Promote(ctx, ref, out.Sha256); e != nil {
		return e
	}
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return e
		}
		rec, ok := snap.Job(id)
		var j api.Job
		if !ok || json.Unmarshal(rec.Value, &j) != nil || j.Status != "running" {
			snap.Close()
			return context.Canceled
		}
		if e := uploadservice.CheckCacheCapacity(ctx, snap, out, s.o.FreeSpace); e != nil {
			snap.Close()
			return e
		}
		existingRaw, existing := snap.Get(storage.CacheEntries, out.AssetId)
		var cache api.CacheEntryRecord
		if existing && json.Unmarshal(existingRaw, &cache) != nil {
			snap.Close()
			return apicore.InternalError()
		}
		rev := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return e
		}
		j.Status = "succeeded"
		n, _ := strconv.ParseUint(j.Revision, 10, 64)
		j.Revision = strconv.FormatUint(n+1, 10)
		cache.AssetId = out.AssetId
		cache.ByteSize = out.ByteSize
		cache.LastAccessedAt = s.o.Clock()
		cache.State = "ready"
		changes := []repository.EntityChange{{Collection: storage.Assets, ID: out.AssetId, Value: raw(out)}, {Collection: storage.CacheEntries, ID: out.AssetId, Value: raw(cache)}, {Collection: renditions, ID: key(source, p), Value: raw(out)}}
		_, e = s.o.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: changes, Jobs: []repository.JobRecord{{ID: id, Value: raw(j)}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e == nil && s.o.Notify != nil {
			s.o.Notify.Notify(jobs.Notification{Job: j, Lane: "invalidation"})
		}
		return e
	}
}

// OpenAsset opens a committed cached rendition for content-addressed sync upload.
func (s *Service) OpenAsset(ctx context.Context, id string) (io.ReadSeekCloser, api.Asset, error) {
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		return nil, api.Asset{}, e
	}
	b, ok := snap.Get(storage.Assets, id)
	var a api.Asset
	if !ok || json.Unmarshal(b, &a) != nil {
		snap.Close()
		return nil, a, apicore.NotFound()
	}
	b, ok = snap.Get(storage.CacheEntries, id)
	var entry api.CacheEntryRecord
	e = snap.Err()
	snap.Close()
	if e != nil {
		return nil, a, e
	}
	if !ok || json.Unmarshal(b, &entry) != nil || entry.State != "ready" {
		return nil, a, apicore.NotFound()
	}
	f, e := s.o.Blobs.OpenBlob(ctx, a.Sha256)
	return f, a, e
}

// SetGuard is called once by composition before any request or schedule starts.
func (s *Service) SetGuard(guard func(context.Context, func() error) error) { s.o.Guard = guard }

// RenditionSources returns canonical source ids for cache eviction and leases.
func RenditionSources(snap repository.Snapshot) (map[string][]string, error) {
	out := map[string][]string{}
	for after := ""; ; {
		rows, next := snap.List(renditions, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			var a api.Asset
			if len(row.ID) < 65 || json.Unmarshal(row.Value, &a) != nil {
				return nil, apicore.InternalError()
			}
			source := "ast_" + row.ID[:32]
			seen := false
			for _, existing := range out[a.AssetId] {
				if existing == source {
					seen = true
					break
				}
			}
			if !seen {
				out[a.AssetId] = append(out[a.AssetId], source)
			}
		}
		if next == "" {
			return out, snap.Err()
		}
		after = next
	}
}

func principalKey(p apicore.Principal) string {
	if p.CredentialGeneration == "" {
		p.CredentialGeneration = "0"
	}
	return p.DeviceID + "\x00" + p.CredentialGeneration
}
func (s *Service) joinLocked(id string, p apicore.Principal) {
	if s.participants[id] == nil {
		s.participants[id] = map[string]apicore.Principal{}
	}
	s.participants[id][principalKey(p)] = apicore.Principal{Kind: p.Kind, DeviceID: p.DeviceID, CredentialGeneration: p.CredentialGeneration}
}

// Allows keeps shared transcode job access limited to devices that resolved it
// with their current media grant and credential generation.
func (s *Service) Allows(p apicore.Principal, id string) bool {
	if p.Kind != apicore.Device || !p.Scopes.Has("media.read") {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.participants[id][principalKey(p)]
	return ok
}
func (s *Service) Owners(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	var owners []string
	for _, p := range s.participants[id] {
		if !seen[p.DeviceID] {
			owners = append(owners, p.DeviceID)
			seen[p.DeviceID] = true
		}
	}
	return owners
}
