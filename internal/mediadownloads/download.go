package mediadownloads

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

type jobInput struct {
	Key     string          `json:"key"`
	Request json.RawMessage `json:"request"`
}

func (s *Service) DownloadTracks(ctx context.Context, c application.Caller, q api.DownloadTracksRequest) (api.Job, error) {
	if s.o.HostDeviceID == nil || q.Body.TargetDeviceId != s.o.HostDeviceID() {
		return api.Job{}, apicore.InvalidRequest()
	}
	if e := s.validate("DownloadTracksRequest", q); e != nil {
		return api.Job{}, e
	}
	if s.o.Blobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	q.Body.TrackIds = append([]string(nil), q.Body.TrackIds...)
	return s.accept(ctx, c, "downloadTracks", "downloadResult", q, func(snap repository.Snapshot) error { return nil }, func(id string) jobs.Runner { return &downloadRunner{s: s, id: id, q: q} })
}
func (s *Service) accept(ctx context.Context, c application.Caller, op, kind string, q any, check func(repository.Snapshot) error, runner func(string) jobs.Runner) (api.Job, error) {
	if c.RequestID == "" {
		return api.Job{}, apicore.InvalidRequest()
	}
	if s.o.Jobs == nil || s.o.Repository == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	k, h := key(c, op), digest(raw(q))
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return api.Job{}, failure(e)
		}
		ok, e := replay(snap, k, h, nil)
		if ok && e == nil {
			defs, err := list[api.JobDefinition](snap, storage.JobDefinitions)
			if err != nil {
				snap.Close()
				return api.Job{}, err
			}
			for _, d := range defs {
				var in jobInput
				if json.Unmarshal(raw(d.Input), &in) == nil && in.Key == k {
					r, found := snap.Job(d.JobId)
					var j api.Job
					if !found || json.Unmarshal(r.Value, &j) != nil {
						snap.Close()
						return j, apicore.InternalError()
					}
					snap.Close()
					j.Status = "queued"
					j.Revision = "1"
					j.Progress = api.JobProgress{Stage: "queued"}
					j.ItemsPageRef = nil
					j.Result = nil
					j.Error = nil
					j.CancelOutcome = nil
					return j, nil
				}
			}
			snap.Close()
			return api.Job{}, apicore.InternalError()
		}
		if e == nil {
			e = check(snap)
		}
		rev := snap.Revision()
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return api.Job{}, failure(e)
		}
		owner := c.Principal
		if owner.Kind == apicore.Local {
			if s.o.HostDeviceID == nil {
				return api.Job{}, apicore.DependencyUnavailable()
			}
			owner.DeviceID = s.o.HostDeviceID()
		}
		j, e := s.o.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, ResultKind: kind, Input: raw(jobInput{Key: k, Request: raw(q)})}, jobs.CommitExtras{ExpectedRevision: &rev, Receipt: &repository.Receipt{Key: k, Response: raw(receipt{Hash: h})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return j, failure(e)
		}
		return j, failure(s.o.Jobs.Start(j.JobId, runner(j.JobId)))
	}
	return api.Job{}, apicore.ResourceBusy()
}

type downloadRunner struct {
	s  *Service
	id string
	q  api.DownloadTracksRequest
}
type prepared struct {
	asset   api.Asset
	entry   *api.CacheEntryRecord
	track   string
	profile string
	err     error
}

func (r *downloadRunner) Run(ctx context.Context, h jobs.JobHandle) error {
	failed := false
	for i, id := range r.q.Body.TrackIds {
		r.s.mu.Lock()
		var p prepared
		profile := "original"
		if r.q.Body.Profile != nil {
			profile = *r.q.Body.Profile
		} else {
			snap, e := r.s.o.Repository.Snapshot(ctx)
			if e != nil {
				r.s.mu.Unlock()
				return e
			}
			v, e := settings(snap)
			snap.Close()
			if e != nil {
				r.s.mu.Unlock()
				return e
			}
			profile = v.Cache.PreferredProfile
		}
		if profile != "original" {
			r.s.mu.Unlock()
			p = r.s.prepareAAC(ctx, id, r.q.Body.Pin, profile)
			r.s.mu.Lock()
		} else {
			p = r.s.prepareProfile(ctx, id, r.q.Body.Pin, &profile)
		}
		e := r.s.commitItem(ctx, r.id, i, p, "")
		r.s.mu.Unlock()
		if e != nil {
			return e
		}
		failed = failed || p.err != nil
	}
	var result api.JobResult
	result.FromDownloadResult(api.DownloadResult{Kind: "downloadResult", AssetsPageRef: api.PageRef{Resource: "/jobs/" + r.id + "/items", Cursor: r.id, SnapshotRevision: strconv.Itoa(len(r.q.Body.TrackIds) + 4)}})
	if e := h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	status := api.JobStatus("succeeded")
	if failed {
		status = "partiallySucceeded"
	}
	return failure(h.Finish(ctx, status, nil))
}
func (s *Service) prepare(ctx context.Context, id string, pin bool) prepared {
	return s.prepareProfile(ctx, id, pin, nil)
}
func (s *Service) prepareProfile(ctx context.Context, id string, pin bool, requested *api.MediaProfile) prepared {
	profile := "original"
	if requested != nil {
		profile = *requested
	} else {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return prepared{err: failure(e)}
		}
		v, e := settings(snap)
		snap.Close()
		if e != nil {
			return prepared{err: e}
		}
		profile = v.Cache.PreferredProfile
	}
	if profile != "original" {
		return s.prepareAAC(ctx, id, pin, profile)
	}
	p := prepared{track: id}
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		p.err = failure(e)
		return p
	}
	track, exists, e := read[api.Track](snap, storage.Tracks, id)
	if e != nil || !exists {
		snap.Close()
		p.err = e
		if p.err == nil {
			p.err = apicore.NotFound()
		}
		return p
	}
	if kind, _ := track.Source.Discriminator(); kind != "file" {
		snap.Close()
		p.err = apicore.MediaFormatUnavailable()
		return p
	}
	if source, err := track.Source.AsFileTrackSource(); err == nil && source.AssetId != nil {
		entry, cached, err := read[api.CacheEntryRecord](snap, storage.CacheEntries, *source.AssetId)
		if err != nil {
			snap.Close()
			p.err = err
			return p
		}
		if cached && entry.State == "ready" {
			a, ok, err := read[api.Asset](snap, storage.Assets, entry.AssetId)
			if err != nil {
				snap.Close()
				p.err = err
				return p
			}
			if ok {
				if _, err := s.o.Blobs.BlobPath(ctx, a.Sha256); err == nil {
					entry.Pinned = entry.Pinned || pin
					entry.LastAccessedAt = s.o.Clock()
					p.asset = a
					p.entry = &entry
					snap.Close()
					return p
				}
			}
		}
	}
	locator, local, e := read[api.FileLocator](snap, storage.FileLocators, id)
	if e != nil {
		snap.Close()
		p.err = e
		return p
	}
	if local {
		f, err := os.Open(locator.Path)
		if err == nil {
			st, err := f.Stat()
			if err == nil && st.Mode().IsRegular() {
				h := sha256.New()
				n, err := io.Copy(h, &contextReader{ctx: ctx, r: f})
				f.Close()
				if err != nil {
					snap.Close()
					p.err = failure(err)
					return p
				}
				hash := hex.EncodeToString(h.Sum(nil))
				p.asset = api.Asset{AssetId: assetID(hash), Sha256: hash, ByteSize: strconv.FormatInt(n, 10), ContentType: http.DetectContentType(nil)}
				entry, cached, ce := read[api.CacheEntryRecord](snap, storage.CacheEntries, p.asset.AssetId)
				snap.Close()
				if ce != nil {
					p.err = ce
					return p
				}
				if cached && entry.State == "ready" {
					entry.Pinned = entry.Pinned || pin
					entry.LastAccessedAt = s.o.Clock()
					p.entry = &entry
				}
				return p
			}
			f.Close()
		}
	}
	provenance, remote, e := read[api.ReplicaProvenance](snap, storage.ReplicaProvenance, id)
	policy, pe := settings(snap)
	u, ue := used(snap)
	snap.Close()
	if e != nil || pe != nil || ue != nil {
		p.err = apicore.InternalError()
		return p
	}
	if !remote || provenance.Quarantined != nil && *provenance.Quarantined {
		p.err = apicore.NotFound()
		return p
	}
	if s.o.Peers == nil {
		p.err = apicore.DependencyUnavailable()
		return p
	}
	return s.downloadRemote(ctx, p, pin, provenance, policy, u, "original")
}
func (s *Service) downloadRemote(ctx context.Context, p prepared, pin bool, provenance api.ReplicaProvenance, policy api.Settings, u uint64, profile string) prepared {
	var e error
	media, e := s.resolvePeer(ctx, provenance.OriginDeviceId, provenance.OriginTrackId, profile)
	if e != nil {
		p.err = failure(e)
		return p
	}
	size, e := number(media.ByteSize)
	decoded, de := hex.DecodeString(media.Sha256)
	if e != nil || de != nil || len(decoded) != sha256.Size || strings.ToLower(media.Sha256) != media.Sha256 || media.Etag != `"`+media.Sha256+`"` || media.AssetId == "" || size > uint64(^uint64(0)>>1) {
		p.err = apicore.PreconditionFailed()
		return p
	}
	minimum, _ := number(policy.Cache.MinimumFreeBytes)
	quota, _ := number(policy.Cache.QuotaBytes)
	free, e := s.free(ctx)
	if e != nil {
		p.err = e
		return p
	}
	if size > free || free-size < minimum || u > ^uint64(0)-size || quota != 0 && (u+size > quota) {
		p.err = apicore.InsufficientStorage()
		return p
	}
	ref, e := s.o.Blobs.Create(ctx)
	if e != nil {
		p.err = failure(e)
		return p
	}
	defer s.o.Blobs.RemoveStaging(context.Background(), ref)
	var offset int64
	for attempt := 0; attempt < 4 && uint64(offset) < size; attempt++ {
		if ctx.Err() != nil {
			p.err = failure(ctx.Err())
			return p
		}
		body, err := s.o.Peers.Read(ctx, provenance.OriginDeviceId, media, offset)
		if err != nil {
			e = err
			continue
		}
		e = nil
		buf := make([]byte, 64*1024)
		for uint64(offset) < size {
			remaining := int64(size) - offset
			n, re := io.ReadFull(body, buf[:min(int64(len(buf)), remaining)])
			if n > 0 {
				if err := s.o.Blobs.Append(ctx, ref, offset, bytes.NewReader(buf[:n]), int64(n)); err != nil {
					e = err
					break
				}
				offset += int64(n)
			}
			if re != nil {
				e = re
				break
			}
		}
		if uint64(offset) == size && e == nil {
			var extra [1]byte
			n, err := body.Read(extra[:])
			if n != 0 || err != io.EOF {
				e = apicore.PreconditionFailed()
			}
		}
		body.Close()
		if ctx.Err() != nil {
			p.err = failure(ctx.Err())
			return p
		}
		if uint64(offset) == size {
			break
		}
	}
	if uint64(offset) != size || e != nil {
		p.err = failure(e)
		if p.err == nil {
			p.err = apicore.DependencyUnavailable()
		}
		return p
	}
	f, e := s.o.Blobs.OpenStaging(ctx, ref)
	if e != nil {
		p.err = failure(e)
		return p
	}
	hash := sha256.New()
	n, e := io.Copy(hash, &contextReader{ctx: ctx, r: f})
	f.Close()
	if e != nil || n != int64(size) || hex.EncodeToString(hash.Sum(nil)) != media.Sha256 {
		p.err = apicore.PreconditionFailed()
		return p
	}
	if e = s.o.Blobs.Promote(ctx, ref, media.Sha256); e != nil {
		p.err = failure(e)
		return p
	}
	p.profile = profile
	p.asset = api.Asset{AssetId: assetID(media.Sha256), Sha256: media.Sha256, ByteSize: media.ByteSize, ContentType: media.ContentType}
	p.entry = &api.CacheEntryRecord{AssetId: p.asset.AssetId, ByteSize: media.ByteSize, Pinned: pin, LastAccessedAt: s.o.Clock(), SourceDeviceId: &provenance.OriginDeviceId, State: "ready"}
	return p
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

// Each batch contains one item, so cancellation and the corresponding entities
// always share the repository revision checked by jobs.Cancel.
func (s *Service) commitItem(ctx context.Context, id string, index int, p prepared, status string) error {
	for attempt := 0; attempt < 8; attempt++ {
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		record, ok := snap.Job(id)
		var job api.Job
		def, has, e := read[api.JobDefinition](snap, storage.JobDefinitions, id)
		if e != nil || !ok || !has || json.Unmarshal(record.Value, &job) != nil {
			snap.Close()
			return apicore.InternalError()
		}
		if job.Status != "running" {
			snap.Close()
			return apicore.Cancelled()
		}
		if p.err == nil && p.entry != nil && p.entry.State == "ready" {
			existing, has, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, p.asset.AssetId)
			if e != nil {
				snap.Close()
				return e
			}
			if has && existing.State == "ready" {
				p.entry.Pinned = p.entry.Pinned || existing.Pinned
			} else if e := uploadservice.CheckCacheCapacity(ctx, snap, p.asset, s.o.FreeSpace); e != nil {
				snap.Close()
				return e
			}
		}
		commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		item := api.JobItem{ItemId: fmt.Sprintf("transfer_%020d", index), Status: "succeeded"}
		if status != "" {
			item.Status = api.JobItemStatus(status)
		}
		if p.err != nil {
			if status == "" {
				item.Status = "failed"
			}
			a := failure(p.err).(*apicore.APIError)
			dto := a.ErrorDTO()
			item.Error = &dto
			if p.entry != nil && p.entry.State == "ready" {
				add(&commit, entity(storage.CacheEntries, p.entry.AssetId, p.entry))
			}
		} else {
			var result api.JobItemResult
			result.FromTransferItemResult(api.TransferItemResult{Kind: "transferItemResult", AssetId: p.asset.AssetId, ByteSize: p.asset.ByteSize})
			item.Result = &result
			if p.entry != nil {
				if p.entry.State == "evicting" {
					add(&commit, repository.EntityChange{Collection: storage.CacheEntries, ID: p.asset.AssetId, Delete: true})
					referenced, err := assetReferencedBy(ctx, snap, p.asset, referenceSize(ctx, s.o.Blobs, p.asset), true)
					if err == nil && !referenced {
						referenced, err = renditionSourceReferenced(snap, p.asset.AssetId)
					}
					if err != nil {
						snap.Close()
						return err
					}
					if !referenced {
						add(&commit, repository.EntityChange{Collection: storage.Assets, ID: p.asset.AssetId, Delete: true})
					}
				} else {
					add(&commit, entity(storage.Assets, p.asset.AssetId, p.asset), entity(storage.CacheEntries, p.asset.AssetId, p.entry))
					if p.profile != "" && p.profile != "original" {
						add(&commit, entity(uploadservice.RenditionCollection, p.asset.Sha256+"/"+p.profile, p.asset))
					}
					if p.track != "" {
						track, ok, err := read[api.Track](snap, storage.Tracks, p.track)
						if err != nil || !ok {
							snap.Close()
							if err != nil {
								return err
							}
							return apicore.NotFound()
						}
						source, err := track.Source.AsFileTrackSource()
						if err != nil {
							snap.Close()
							return apicore.PreconditionFailed()
						}
						source.AssetId = &p.asset.AssetId
						if err = track.Source.FromFileTrackSource(source); err != nil {
							snap.Close()
							return apicore.InternalError()
						}
						track.Revision = next(snap.Revision())
						add(&commit, entity(storage.Tracks, p.track, track))
					}
				}
			}
		}
		revision := next(job.Revision)
		pageID := fmt.Sprintf("%s/%020d", id, def.ItemPages)
		page := api.JobItemPage{Items: []api.JobItem{item}, Revision: revision, SnapshotCursor: pageID, EventWatermark: next(snap.Revision())}
		def.ItemPages++
		job.Revision = revision
		job.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + id + "/items", Cursor: id, SnapshotRevision: revision}
		job.Progress = api.JobProgress{Stage: "writing", ItemsDone: index + 1}
		add(&commit, entity(storage.JobItems, pageID, page), entity(storage.JobDefinitions, id, def))
		commit.Jobs = []repository.JobRecord{{ID: id, Value: raw(job)}}
		commit.Receipts = []repository.Receipt{{Key: fmt.Sprintf("media:%s:%020d", id, index), Response: raw(item)}}
		e = snap.Err()
		snap.Close()
		if e != nil {
			return failure(e)
		}
		_, e = s.o.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}

// referenceSize is the byte length of the content whose digest is a.Sha256, so a locator of any other
// length cannot hold those bytes. It is the blob's size when the blob exists, else the recorded size,
// and -1 when neither is known (no size filter then).
func referenceSize(ctx context.Context, blobs BlobStore, a api.Asset) int64 {
	if path, err := blobs.BlobPath(ctx, a.Sha256); err == nil {
		if info, err := os.Stat(path); err == nil {
			return info.Size()
		}
	}
	if n, err := strconv.ParseInt(a.ByteSize, 10, 64); err == nil && n >= 0 {
		return n
	}
	return -1
}

// assetReferencedBy checks durable references. With byContent false it compares locator identity
// only (the locator path is the blob name) and opens no locator file. With byContent true a locator
// whose file has the same length as size (-1: unknown) is read and its SHA-256 compared with a.Sha256.
// Cancellation is checked before each locator.
func assetReferencedBy(ctx context.Context, snap repository.Snapshot, a api.Asset, size int64, byContent bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	tracks, e := list[api.Track](snap, storage.Tracks)
	if e != nil {
		return false, e
	}
	for _, track := range tracks {
		source, err := track.Source.AsFileTrackSource()
		if err != nil || source.AssetId == nil || *source.AssetId != a.AssetId {
			continue
		}
		if _, ok := snap.Get(storage.FileLocators, track.Id); ok {
			return true, nil
		}
		if snap.Err() != nil {
			return false, apicore.InternalError()
		}
	}
	locators, e := list[api.FileLocator](snap, storage.FileLocators)
	if e != nil {
		return false, e
	}
	for _, v := range locators {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if filepath.Base(v.Path) == a.Sha256 {
			return true, nil
		}
		if !byContent {
			continue
		}
		if size >= 0 {
			info, err := os.Stat(v.Path)
			if err != nil || info.Size() != size {
				continue
			}
		}
		f, e := os.Open(v.Path)
		if e != nil {
			continue
		}
		hash := sha256.New()
		_, e = io.Copy(hash, f)
		f.Close()
		if e != nil {
			return false, apicore.InternalError()
		}
		if hex.EncodeToString(hash.Sum(nil)) == a.Sha256 {
			return true, nil
		}
	}
	return false, nil
}
