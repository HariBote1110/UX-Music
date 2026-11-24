package librarymetadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (r *runner) runImport(ctx context.Context, h jobs.JobHandle) error {
	paths := r.work.Paths
	bad := 0
	var lastFailure *api.ApiError
	for i, path := range paths {
		item := api.JobItem{ItemId: fmt.Sprintf("artwork_%020d", i), Status: "succeeded"}
		entities, e := r.prepareArtwork(ctx, path, &item)
		if e != nil {
			failItem(&item, e)
			bad++
			lastFailure = item.Error
		}
		if e = r.commitArtwork(ctx, i, entities, item); e != nil {
			return e
		}
	}
	ref, err := r.resultPageRef(ctx)
	if err != nil {
		return err
	}
	var result api.JobResult
	_ = result.FromLocalFileImportResult(api.LocalFileImportResult{Kind: "localFileImportResult", AddedTrackIdsRef: ref, FailedItemsRef: ref})
	if e := h.SetResult(ctx, result); e != nil {
		return failure(e)
	}
	status := api.JobStatus("succeeded")
	if bad > 0 {
		status = "partiallySucceeded"
	}
	if bad > 0 && bad == len(paths) {
		status = "failed"
	}
	return failure(h.Finish(ctx, status, lastFailureForStatus(status, lastFailure)))
}
func (r *runner) prepareArtwork(ctx context.Context, path string, item *api.JobItem) ([]repository.EntityChange, error) {
	if !filepath.IsAbs(path) {
		return nil, apicore.InvalidRequest()
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<20 {
		f.Close()
		return nil, apicore.PayloadTooLarge()
	}
	b, e := readLimited(f, 32<<20)
	f.Close()
	if e != nil {
		return nil, e
	}
	_, _, e = image.DecodeConfig(bytes.NewReader(b))
	if e != nil {
		return nil, apicore.MediaFormatUnavailable()
	}
	hash := digest(b)
	id := "art_" + hash[:32]
	asset := api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: strconv.Itoa(len(b)), ContentType: http.DetectContentType(b)}
	if e = r.service.options.Artwork.Put(ctx, id, b); e != nil {
		return nil, e
	}
	d := api.ArtworkDescriptor{ArtworkId: id, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{AssetId: asset.AssetId, ByteSize: asset.ByteSize, Sha256: hash, Kind: "original", RenditionId: "rend_" + hash[:32]}}}
	if e = r.service.validate("ArtworkDescriptor", d); e != nil {
		return nil, e
	}
	var result api.JobItemResult
	if e = result.FromArtworkImportItemResult(api.ArtworkImportItemResult{Kind: "artworkImportItemResult", ArtworkId: id, AssetId: asset.AssetId, Sha256: hash, ByteSize: asset.ByteSize, MediaType: asset.ContentType}); e != nil {
		return nil, apicore.InternalError()
	}
	item.Result = &result
	item.ItemId = id + "_" + item.ItemId
	return []repository.EntityChange{{Collection: storage.Assets, ID: asset.AssetId, Value: raw(asset)}, {Collection: storage.ArtworkDescriptors, ID: id, Value: raw(d)}}, nil
}
func (r *runner) commitArtwork(ctx context.Context, index int, entities []repository.EntityChange, item api.JobItem) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := r.service.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		for _, entity := range entities {
			q.Entities = append(q.Entities, entity)
			q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: entity.Collection, ID: entity.ID, Value: entity.Value})
		}
		e = r.addJob(snap, &q, index, []api.JobItem{item})
		readErr := snap.Err()
		snap.Close()
		if e != nil {
			return e
		}
		if readErr != nil {
			return failure(readErr)
		}
		_, e = r.service.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			failItem(&item, e)
			if saveErr := r.persistFailure(ctx, index, item); saveErr != nil {
				return saveErr
			}
			return failure(e)
		}
		return nil
	}
	failItem(&item, apicore.ResourceBusy())
	if e := r.persistFailure(ctx, index, item); e != nil {
		return e
	}
	return apicore.ResourceBusy()
}

func readLimited(r io.Reader, n int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, n+1))
	if e == nil && int64(len(b)) > n {
		e = apicore.PayloadTooLarge()
	}
	return b, e
}
