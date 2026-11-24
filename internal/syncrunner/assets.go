package syncrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func changeTrack(ch api.SyncChange) (api.Track, bool) {
	if ch.Payload == nil {
		return api.Track{}, false
	}
	kind, b, e := payload(*ch.Payload)
	if e != nil || kind != "track" {
		return api.Track{}, false
	}
	var tr api.Track
	if json.Unmarshal(b, &tr) != nil {
		return tr, false
	}
	return tr, true
}
func trackAsset(tr api.Track) string {
	var src struct {
		AssetId string `json:"assetId"`
	}
	_ = json.Unmarshal(raw(tr.Source), &src)
	if src.AssetId != "" {
		return src.AssetId
	}
	if tr.Availability.AssetId != nil {
		return *tr.Availability.AssetId
	}
	return ""
}
func (s *Service) assets(ctx context.Context, id, peer, direction string, c application.Caller, changes []api.SyncChange, result api.SyncImportResult, archive *TransferArchive) error {
	if direction == "push" {
		seen := map[string]bool{}
		for _, ch := range changes {
			accepted := false
			for _, item := range result.Items {
				if item.ChangeId == ch.ChangeId && item.Status != "rejected" {
					accepted = true
					break
				}
			}
			if !accepted {
				continue
			}
			tr, ok := changeTrack(ch)
			kind, _ := tr.Source.Discriminator()
			if !ok || kind != "file" {
				continue
			}
			asset := trackAsset(tr)
			key := asset
			if key == "" {
				snap, e := s.options.Repository.Snapshot(ctx)
				if e != nil {
					return e
				}
				_, local := snap.Get(storage.FileLocators, tr.Id)
				e = snap.Err()
				snap.Close()
				if e != nil {
					return e
				}
				if !local {
					continue
				}
				key = "track:" + tr.Id
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			if e := s.pushAsset(ctx, id, peer, c, asset, &tr); e != nil {
				return e
			}
		}
		return nil
	}
	ids := []string{}
	importedIDs := map[string]bool{}
	for _, item := range result.Items {
		if item.Status == "applied" || item.Status == "duplicate" {
			importedIDs[item.ChangeId] = true
		}
	}
	for _, ch := range changes {
		if !importedIDs[ch.ChangeId] {
			continue
		}
		if tr, ok := changeTrack(ch); ok {
			ids = append(ids, tr.Id)
		}
	}
	return s.downloadReplicas(ctx, ids, archive)
}

func (s *Service) downloadReplicas(ctx context.Context, candidates []string, archive *TransferArchive) error {
	ids := []string{}
	seen := map[string]bool{}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	for _, id := range candidates {
		if seen[id] {
			continue
		}
		seen[id] = true
		tr, imported, err := read[api.Track](snap, storage.Tracks, id)
		if err != nil {
			snap.Close()
			return err
		}
		kind, _ := tr.Source.Discriminator()
		if !imported || kind != "file" {
			continue
		}
		if _, local := snap.Get(storage.FileLocators, id); local {
			continue
		}
		asset := trackAsset(tr)
		if asset != "" {
			_, hasAsset := snap.Get(storage.Assets, asset)
			cache, hasCache, err := read[api.CacheEntryRecord](snap, storage.CacheEntries, asset)
			if err != nil {
				snap.Close()
				return err
			}
			// Only a ready cache entry proves local audio. An asset record with no
			// cache entry (and, checked above, no file locator) has no local file,
			// so the track still needs its download.
			if hasAsset && hasCache && cache.State == "ready" {
				continue
			}
		}
		ids = append(ids, id)
	}
	e = snap.Err()
	snap.Close()
	if e != nil {
		return failure(e)
	}
	if len(ids) == 0 {
		return nil
	}
	if s.options.Downloader == nil {
		return apicore.DependencyUnavailable()
	}
	caller, e := s.command(application.Caller{Principal: apicore.LocalPrincipal()})
	if e != nil {
		return e
	}
	job, e := s.options.Downloader.DownloadTracks(ctx, caller, api.DownloadTracksRequest{Body: api.DownloadCreate{TrackIds: ids, TargetDeviceId: s.options.HostDeviceID(), Pin: false}})
	if e != nil {
		return e
	}
	if e = s.validate("Job", job); e != nil {
		return apicore.DependencyUnavailable()
	}
	if err := s.awaitChild(ctx, job.JobId); err != nil {
		return recordUnservable(ctx, s, job.JobId, ids, archive, err)
	}
	return nil
}

// recordUnservable turns per-track audio failures of a finished child download into rejections of those
// tracks. A child that failed as a whole (no per-track items) keeps its error, so a real transport failure
// still pauses the run.
func recordUnservable(ctx context.Context, s *Service, childID string, ids []string, archive *TransferArchive, cause error) error {
	// Cancellation is not a per-track failure: converting it into rejections would
	// permanently refuse tracks the run never actually attempted.
	if ctx.Err() != nil {
		return cause
	}
	var causeErr *apicore.APIError
	if errors.As(cause, &causeErr) && causeErr.Code == "cancelled" {
		return cause
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	type failedTrack struct {
		track string
		err   *api.ApiError
	}
	var failed []failedTrack
	for i, track := range ids {
		page, ok, err := read[api.JobItemPage](snap, storage.JobItems, fmt.Sprintf("%s/%020d", childID, i))
		if err != nil {
			snap.Close()
			return err
		}
		if !ok {
			continue
		}
		for _, item := range page.Items {
			if item.Status == "failed" && item.Error != nil {
				failed = append(failed, failedTrack{track: track, err: item.Error})
			}
		}
	}
	snap.Close()
	if len(failed) == 0 || archive == nil {
		return cause
	}
	if archive.RejectedEntities == nil {
		archive.RejectedEntities = map[string]string{}
	}
	for _, f := range failed {
		change := "audio:" + f.track
		archive.Rejected = append(archive.Rejected, api.SyncImportItemResult{ChangeId: api.ChangeId(change), Status: "rejected", Error: f.err})
		archive.RejectedEntities[change] = f.track
	}
	return nil
}
func (s *Service) awaitChild(ctx context.Context, id string) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		j, _, e := loadJob(snap, id)
		snap.Close()
		if e != nil {
			return e
		}
		switch j.Status {
		case "succeeded":
			return nil
		case "failed", "partiallySucceeded", "interrupted":
			if j.Error != nil {
				return &apicore.APIError{Code: string(j.Error.Code), Message: j.Error.Message, Retryable: j.Error.Retryable}
			}
			return apicore.DependencyUnavailable()
		case "cancelled":
			return apicore.Cancelled()
		}
		select {
		case <-ctx.Done():
			if canceller, ok := s.options.Jobs.(interface {
				Cancel(context.Context, apicore.Principal, string) (api.Job, error)
			}); ok {
				cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				_, _ = canceller.Cancel(cancelCtx, apicore.LocalPrincipal(), id)
				cancel()
			}
			return failure(ctx.Err())
		case <-ticker.C:
		}
	}
}
func (s *Service) pushAsset(ctx context.Context, jobID, peer string, c application.Caller, assetID string, tracks ...*api.Track) error {
	if s.options.Uploader == nil {
		return apicore.DependencyUnavailable()
	}
	file, asset, open, e := s.pushSource(ctx, assetID, tracks)
	if e != nil {
		return failure(e)
	}
	if file == nil {
		return apicore.InternalError()
	}
	// The returned asset must be the one that was asked for; on the track-locator
	// path (empty requested ID) it must at least carry an identity of its own.
	if asset.AssetId == "" || assetID != "" && asset.AssetId != assetID || s.validate("Asset", asset) != nil {
		file.Close()
		return apicore.InternalError()
	}
	assetID = asset.AssetId
	var rendition *api.UploadRendition
	profile, e := s.pushEncoding(ctx, jobID)
	if e != nil {
		file.Close()
		return e
	}
	if profile != "original" {
		file.Close()
		if s.options.Transcoder == nil {
			return apicore.DependencyUnavailable()
		}
		source := asset
		owner := apicore.LocalPrincipal()
		owner.DeviceID = s.options.HostDeviceID()
		asset, e = s.options.Transcoder.Ensure(ctx, owner, source, profile, open)
		if e != nil {
			return e
		}
		file, e = s.options.Transcoder.Open(ctx, source, profile)
		if e != nil {
			return e
		}
		rendition = &api.UploadRendition{Source: source, Profile: profile}
	}
	if len(tracks) > 0 {
		if rendition == nil {
			rendition = &api.UploadRendition{Source: asset, Profile: "original"}
		}
		rendition.TrackId = &tracks[0].Id
	}
	defer file.Close()
	size, e := strconv.ParseUint(asset.ByteSize, 10, 63)
	if e != nil {
		return apicore.InternalError()
	}
	trackKey := ""
	if rendition != nil && rendition.TrackId != nil {
		trackKey = *rendition.TrackId
	}
	key := "syncrunner:upload:" + digest([]string{peer, assetID, asset.Sha256, c.Principal.CredentialGeneration, profile, trackKey})
	state, found, e := s.uploadState(ctx, key)
	if e != nil {
		return e
	}
	if found && state.Complete {
		return nil
	}
	if !found {
		c.RequestID = "sync_upload_" + digest(key)
		upload, e := s.options.Peers.CreateUpload(ctx, peer, c, api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: asset.ByteSize, Sha256: asset.Sha256, ContentType: asset.ContentType, Purpose: "sync", Rendition: rendition}})
		if e != nil {
			return e
		}
		if s.validate("Upload", upload) != nil {
			return apicore.DependencyUnavailable()
		}
		state.Upload = upload
		if e = s.saveUpload(ctx, jobID, key, state); e != nil {
			return e
		}
	}
	upload := state.Upload
	offset, e := strconv.ParseUint(upload.Offset, 10, 63)
	if e != nil || offset > size {
		return apicore.DependencyUnavailable()
	}
	for offset < size {
		if _, e = s.prepare(ctx, peer); e != nil {
			return e
		}
		if _, e = file.Seek(int64(offset), io.SeekStart); e != nil {
			return failure(e)
		}
		length := size - offset
		if length > 1<<20 {
			length = 1 << 20
		}
		c.RequestID = "sync_bytes_" + digest([]string{peer, upload.UploadId, number(offset), number(length)})
		response, e := s.options.Peers.WriteUpload(ctx, peer, c, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: upload.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: number(offset)}, Transfer: api.UploadBytes{Offset: number(offset), ByteSize: number(length)}}, io.LimitReader(file, int64(length)))
		if e != nil {
			return e
		}
		if response.Offset != number(offset+length) {
			return apicore.DependencyUnavailable()
		}
		offset += length
		state.Upload.Offset = number(offset)
		if e = s.saveUpload(ctx, jobID, key, state); e != nil {
			return e
		}
	}
	c.RequestID = "sync_commit_" + digest([]string{peer, upload.UploadId})
	receipt, e := s.options.Peers.CommitUpload(ctx, peer, c, api.CommitUploadRequest{Path: api.CommitUploadPath{Id: upload.UploadId}, Body: api.UploadCommit{ExpectedByteSize: asset.ByteSize, Sha256: asset.Sha256}})
	if e != nil {
		return e
	}
	if s.validate("Asset", receipt) != nil || receipt.AssetId != asset.AssetId || receipt.Sha256 != asset.Sha256 || receipt.ByteSize != asset.ByteSize {
		return apicore.DependencyUnavailable()
	}
	state.Complete = true
	return s.saveUpload(ctx, jobID, key, state)
}

type uploadState struct {
	Upload   api.Upload
	Complete bool
}

func (s *Service) uploadState(ctx context.Context, key string) (uploadState, bool, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return uploadState{}, false, failure(e)
	}
	defer snap.Close()
	r, ok := snap.Receipt(key)
	var state uploadState
	if ok && json.Unmarshal(r.Response, &state) != nil {
		return state, false, apicore.InternalError()
	}
	return state, ok, failure(snap.Err())
}
func (s *Service) saveUpload(ctx context.Context, id, key string, state uploadState) error {
	return s.jobCommit(ctx, id, key+":"+digest(state), func(_ repository.Snapshot, _ string, q *repository.CommitRequest, _ *api.Job, _ *api.JobDefinition) error {
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: raw(state)})
		return nil
	})
}
