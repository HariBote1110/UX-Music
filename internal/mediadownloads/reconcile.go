package mediadownloads

import (
	"context"
	"errors"
	"slices"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// ReconcileReport counts successfully committed repairs and durable deletions.
type ReconcileReport struct {
	RestoredEntries int
	DeletedEntries  int
	DeletedBlobs    int
}

// Reconcile repairs interrupted evictions and collects unreferenced final blobs.
// It never inspects or removes upload staging.
func (s *Service) Reconcile(ctx context.Context) (ReconcileReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var report ReconcileReport
	if s.o.Repository == nil || s.o.Blobs == nil || s.o.Leases == nil {
		return report, apicore.DependencyUnavailable()
	}
	conflicts := 0
	for {
		snap, err := s.o.Repository.Snapshot(ctx)
		if err != nil {
			return report, failure(err)
		}
		entries, err := list[api.CacheEntryRecord](snap, storage.CacheEntries)
		commit := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		restored, deleted := 0, 0
		if err == nil {
			for _, entry := range entries {
				if err = ctx.Err(); err != nil {
					break
				}
				if entry.State != "evicting" {
					continue
				}
				a, ok, e := read[api.Asset](snap, storage.Assets, entry.AssetId)
				if e != nil {
					err = e
					break
				}
				if !ok {
					err = apicore.InternalError()
					break
				}
				e = s.o.Blobs.WithBlobLock(ctx, a.Sha256, func() error {
					hashes, e := s.o.Blobs.ListBlobs(ctx)
					if e != nil {
						return e
					}
					switch {
					case slices.Contains(hashes, a.Sha256):
						entry.State = "ready"
						add(&commit, entity(storage.CacheEntries, entry.AssetId, entry))
						restored++
					default:
						add(&commit, repository.EntityChange{Collection: storage.CacheEntries, ID: entry.AssetId, Delete: true})
						deleted++
					}
					return nil
				})
				if e != nil {
					err = e
					break
				}
				if len(commit.Entities) == 200 {
					break
				}
			}
		}
		snap.Close()
		if err != nil {
			return report, failure(err)
		}
		if len(commit.Entities) == 0 {
			break
		}
		// The revision makes each repair batch a distinct internal receipt.
		key := "media:reconcile:" + digest(raw([]any{commit.ExpectedRevision, commit.Entities}))
		commit.Receipts = []repository.Receipt{{Key: key, Response: raw(ReconcileReport{RestoredEntries: restored, DeletedEntries: deleted})}}
		_, err = s.o.Repository.Commit(ctx, commit)
		if errors.Is(err, repository.ErrRevisionConflict) {
			conflicts++
			if conflicts == 8 {
				return report, apicore.ResourceBusy()
			}
			continue
		}
		if err != nil {
			return report, failure(err)
		}
		conflicts = 0
		report.RestoredEntries += restored
		report.DeletedEntries += deleted
	}
	hashes, err := s.o.Blobs.ListBlobs(ctx)
	if err != nil {
		return report, failure(err)
	}
	for _, hash := range hashes {
		if err = ctx.Err(); err != nil {
			return report, failure(err)
		}
		err = s.o.Blobs.WithBlobLock(ctx, hash, func() error {
			snap, err := s.o.Repository.Snapshot(ctx)
			if err != nil {
				return err
			}
			a := api.Asset{AssetId: assetID(hash), Sha256: hash}
			referenced, err := blobReferenced(ctx, snap, a, -1, true, false)
			snap.Close()
			if err != nil {
				return err
			}
			if referenced || s.o.Leases.ActiveLease(a.AssetId) {
				return nil
			}
			if err = s.o.Blobs.DeleteBlob(ctx, hash); err != nil {
				return err
			}
			report.DeletedBlobs++
			return nil
		})
		if err != nil {
			return report, failure(err)
		}
	}
	return report, nil
}
