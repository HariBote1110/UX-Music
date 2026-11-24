package mediadownloads

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

func liveFile(path string) bool {
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	return e == nil && st.Mode().IsRegular()
}
func (s *Service) EvictCache(ctx context.Context, c application.Caller, q api.EvictCacheRequest) (api.Job, error) {
	if c.Principal.Kind != apicore.Local {
		return api.Job{}, apicore.PermissionDenied()
	}
	if e := s.validate("EvictCacheRequest", q); e != nil {
		return api.Job{}, e
	}
	if s.o.Leases == nil || s.o.Blobs == nil {
		return api.Job{}, apicore.DependencyUnavailable()
	}
	if q.Body.TrackIds != nil {
		ids := append([]string{}, (*q.Body.TrackIds)...)
		q.Body.TrackIds = &ids
	}
	return s.accept(ctx, c, "evictCache", "cacheEvictionResult", q, func(snap repository.Snapshot) error {
		if q.Body.ExpectedRevision != snap.Revision() {
			e := apicore.RevisionConflict()
			e.CurrentRevision = snap.Revision()
			return e
		}
		v, e := settings(snap)
		if e != nil {
			return e
		}
		if v.Cache.EvictionPolicy == "manual" && q.Body.TrackIds == nil {
			return apicore.InvalidRequest()
		}
		return nil
	}, func(id string) jobs.Runner { return &evictionRunner{s: s, id: id, q: q} })
}

type evictionRunner struct {
	s  *Service
	id string
	q  api.EvictCacheRequest
}
type victim struct {
	entry api.CacheEntryRecord
	asset api.Asset
	plays uint64
}

func (r *evictionRunner) victims(ctx context.Context) ([]victim, error) {
	snap, e := r.s.o.Repository.Snapshot(ctx)
	if e != nil {
		return nil, failure(e)
	}
	defer snap.Close()
	entries, e := list[api.CacheEntryRecord](snap, storage.CacheEntries)
	if e != nil {
		return nil, e
	}
	tracks, e := list[api.Track](snap, storage.Tracks)
	if e != nil {
		return nil, e
	}
	named := map[string]bool{}
	counts := map[string]uint64{}
	for _, t := range tracks {
		loc, ok, e := read[api.FileLocator](snap, storage.FileLocators, t.Id)
		if e != nil {
			return nil, e
		}
		hasLocator := ok
		id := ""
		if source, err := t.Source.AsFileTrackSource(); err == nil && source.AssetId != nil {
			id = *source.AssetId
		}
		if id == "" && !hasLocator {
			source, ok, e := read[api.Asset](snap, uploadservice.TrackSourceCollection, t.Id)
			if e != nil {
				return nil, e
			}
			if !ok {
				continue
			}
			id = source.AssetId
		}
		if id == "" {
			basename := filepath.Base(loc.Path)
			if b, err := hex.DecodeString(basename); err == nil && len(b) == sha256.Size {
				id = assetID(basename)
			}
		}
		if id == "" {
			f, err := os.Open(loc.Path)
			if err != nil {
				continue
			}
			h := sha256.New()
			_, err = io.Copy(h, &contextReader{ctx: ctx, r: f})
			f.Close()
			if err != nil {
				return nil, failure(err)
			}
			id = assetID(hex.EncodeToString(h.Sum(nil)))
		}
		stats, ok, e := read[api.TrackStatistics](snap, storage.TrackStatistics, t.Id)
		if e != nil {
			return nil, e
		}
		if !ok {
			stats = t.Statistics
		}
		n, e := number(stats.PlayCount)
		if e != nil {
			return nil, e
		}
		if counts[id] > ^uint64(0)-n {
			return nil, apicore.InternalError()
		}
		counts[id] += n
		if r.q.Body.TrackIds != nil {
			for _, track := range *r.q.Body.TrackIds {
				if track == t.Id {
					named[id] = true
				}
			}
		}
	}
	aliases, e := transcode.RenditionSources(snap)
	if e != nil {
		return nil, e
	}
	sourceCounts := maps.Clone(counts)
	for rendition, sources := range aliases {
		for _, source := range sources {
			if named[source] {
				named[rendition] = true
			}
			if rendition != source {
				n := sourceCounts[source]
				if counts[rendition] > ^uint64(0)-n {
					return nil, apicore.InternalError()
				}
				counts[rendition] += n
			}
		}
	}
	out := []victim{}
	for _, entry := range entries {
		if entry.State != "ready" && entry.State != "evicting" {
			continue
		}
		if r.q.Body.TrackIds != nil && !named[entry.AssetId] {
			continue
		}
		a, ok, e := read[api.Asset](snap, storage.Assets, entry.AssetId)
		if e != nil {
			return nil, e
		}
		if !ok {
			return nil, apicore.InternalError()
		}
		out = append(out, victim{entry: entry, asset: a, plays: counts[entry.AssetId]})
	}
	v, e := settings(snap)
	if e != nil {
		return nil, e
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if v.Cache.EvictionPolicy == "leastPlayed" && a.plays != b.plays {
			return a.plays < b.plays
		}
		if !a.entry.LastAccessedAt.Equal(b.entry.LastAccessedAt) {
			return a.entry.LastAccessedAt.Before(b.entry.LastAccessedAt)
		}
		return a.entry.AssetId < b.entry.AssetId
	})
	return out, nil
}
func (r *evictionRunner) Run(ctx context.Context, h jobs.JobHandle) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	victims, e := r.victims(ctx)
	if e != nil {
		return e
	}
	target, _ := number(r.q.Body.TargetFreeBytes)
	var freed uint64
	failed := false
	index := 0
	for _, v := range victims {
		if r.q.Body.TrackIds == nil {
			free, e := r.s.free(ctx)
			if e != nil {
				return e
			}
			if free >= target {
				break
			}
		}
		p := prepared{asset: v.asset}
		if v.entry.Pinned && r.q.Body.TrackIds == nil || r.s.o.Leases.ActiveLease(v.entry.AssetId) {
			p.err = apicore.ResourceBusy()
			if e = r.s.commitItem(ctx, r.id, index, p, "skipped"); e != nil {
				return e
			}
			index++
			continue
		}
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		e = r.mark(ctx, v.entry)
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		status := ""

		err := r.s.o.Blobs.WithBlobLock(ctx, v.asset.Sha256, func() error {
			snap, err := r.s.o.Repository.Snapshot(ctx)
			if err != nil {
				return failure(err)
			}
			referenced, err := blobReferenced(ctx, snap, v.asset, referenceSize(ctx, r.s.o.Blobs, v.asset), false, true)
			snap.Close()
			if err != nil {
				return err
			}
			if referenced || r.s.o.Leases.ActiveLease(v.entry.AssetId) {
				return apicore.ResourceBusy()
			}
			return r.s.o.Blobs.DeleteBlob(ctx, v.asset.Sha256)
		})
		if err != nil {
			p.err = failure(err)
			p.entry = &v.entry
			var a *apicore.APIError
			if errors.As(err, &a) && a.Code == "resource_busy" {
				status = "skipped"
			}
		} else {
			v.entry.State = "evicting"
			p.entry = &v.entry
			n, _ := number(v.entry.ByteSize)
			freed += n
		}

		if e = r.s.commitItem(ctx, r.id, index, p, status); e != nil {
			return e
		}
		failed = failed || p.err != nil
		index++
	}
	var result api.JobResult
	result.FromCacheEvictionResult(api.CacheEvictionResult{Kind: "cacheEvictionResult", FreedBytes: strconv.FormatUint(freed, 10)})
	if e = h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	status := api.JobStatus("succeeded")
	if failed {
		status = "partiallySucceeded"
	}
	return failure(h.Finish(ctx, status, nil))
}
func (r *evictionRunner) mark(ctx context.Context, v api.CacheEntryRecord) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.s.o.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		record, ok := snap.Job(r.id)
		var job api.Job
		if !ok || json.Unmarshal(record.Value, &job) != nil || job.Status != "running" {
			snap.Close()
			return apicore.Cancelled()
		}
		current, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, v.AssetId)
		if e != nil || !ok {
			snap.Close()
			return apicore.NotFound()
		}
		if current.Pinned && r.q.Body.TrackIds == nil {
			snap.Close()
			return apicore.ResourceBusy()
		}
		current.State = "evicting"
		commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		add(&commit, entity(storage.CacheEntries, v.AssetId, current))
		snap.Close()
		_, e = r.s.o.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}

// blobReferenced checks durable references while the caller holds the blob guard.
// byContent false skips reading locator files; size is passed through (see assetReferencedBy).
func blobReferenced(ctx context.Context, snap repository.Snapshot, a api.Asset, size int64, includeAssets, byContent bool) (bool, error) {
	referenced, err := assetReferencedBy(ctx, snap, a, size, byContent)
	if err != nil || referenced {
		return referenced, err
	}
	assets, err := list[api.Asset](snap, storage.Assets)
	if err != nil {
		return false, err
	}
	hashes := map[string]string{}
	for _, asset := range assets {
		hashes[asset.AssetId] = asset.Sha256
		// Another asset record over the same content is a reference even when
		// the caller is evicting a's own record (includeAssets false): deleting
		// the shared blob would break that asset.
		if asset.Sha256 == a.Sha256 && (includeAssets || asset.AssetId != a.AssetId) {
			return true, nil
		}
	}
	entries, err := list[api.CacheEntryRecord](snap, storage.CacheEntries)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if (includeAssets || entry.State == "ready") && (entry.AssetId == a.AssetId || hashes[entry.AssetId] == a.Sha256) {
			return true, nil
		}
	}
	return false, nil
}
