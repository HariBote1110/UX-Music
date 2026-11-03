package mediadownloads

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) PlanPrefetch(ctx context.Context, c application.Caller, q api.PlanPrefetchRequest) (api.TransferPlan, error) {
	var out api.TransferPlan
	if c.RequestID == "" {
		return out, apicore.InvalidRequest()
	}
	if e := s.validate("PlanPrefetchRequest", q); e != nil {
		return out, e
	}
	if s.o.Sessions == nil {
		return out, apicore.DependencyUnavailable()
	}
	k, h := key(c, "planPrefetch"), digest(raw(q))
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return out, failure(e)
		}
		if ok, e := replay(snap, k, h, &out); ok || e != nil {
			snap.Close()
			return out, e
		}
		queue, e := s.o.Sessions.ReadQueue(ctx, c, snap, q.Body.SessionId)
		if e != nil {
			snap.Close()
			return out, failure(e)
		}
		ids := ordered(queue)
		out.Items = []api.MediaResource{}
		for _, id := range ids {
			track, ok, e := read[api.Track](snap, storage.Tracks, id)
			if e != nil {
				snap.Close()
				return out, e
			}
			if !ok {
				continue
			}
			if kind, _ := track.Source.Discriminator(); kind != "file" {
				continue
			}
			locator, local, e := read[api.FileLocator](snap, storage.FileLocators, id)
			if e != nil {
				snap.Close()
				return out, e
			}
			available := local && liveFile(locator.Path)
			var resource api.MediaResource
			if !available {
				if source, e := track.Source.AsFileTrackSource(); e == nil && source.AssetId != nil && s.o.Blobs != nil {
					entry, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, *source.AssetId)
					if e != nil {
						snap.Close()
						return out, e
					}
					asset, exists, e := read[api.Asset](snap, storage.Assets, *source.AssetId)
					if e != nil {
						snap.Close()
						return out, e
					}
					if ok && exists && entry.State == "ready" {
						if _, err := s.o.Blobs.BlobPath(ctx, asset.Sha256); err == nil {
							available = true
							resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: asset.AssetId})
						}
					}
				}
			}
			if !available {
				continue
			}
			if kind, _ := resource.Discriminator(); kind == "" {
				resource.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: id})
			}
			out.Items = append(out.Items, resource)
			if len(out.Items) == 200 {
				break
			}
		}
		s.randomMu.Lock()
		b := make([]byte, 16)
		_, e = io.ReadFull(s.o.Random, b)
		s.randomMu.Unlock()
		if e != nil {
			snap.Close()
			return out, apicore.InternalError()
		}
		out.PlanId = "plan_" + hex.EncodeToString(b)
		rev := snap.Revision()
		e = snap.Err()
		snap.Close()
		if e != nil {
			return out, failure(e)
		}
		_, e = s.o.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Receipts: []repository.Receipt{{Key: k, Response: raw(receipt{Hash: h, Result: raw(out)})}}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return out, apicore.ResourceBusy()
}
func ordered(q api.PlaybackQueueRecord) []string {
	entries := map[string]string{}
	for _, v := range q.Entries {
		entries[v.EntryId] = v.TrackId
	}
	order := q.PlayOrder
	if len(order) == 0 {
		for _, v := range q.Entries {
			order = append(order, v.EntryId)
		}
	}
	start := 0
	if q.CurrentEntryId != nil {
		for i, id := range order {
			if id == *q.CurrentEntryId {
				start = i
				break
			}
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for n := 0; n < len(order); n++ {
		i := start + n
		if i >= len(order) {
			if q.Policy.Repeat != "all" {
				break
			}
			i %= len(order)
		}
		entry := order[i]
		if !seen[entry] && entries[entry] != "" {
			out = append(out, entries[entry])
			seen[entry] = true
		}
		if q.Policy.Repeat == "one" {
			break
		}
	}
	return out
}
