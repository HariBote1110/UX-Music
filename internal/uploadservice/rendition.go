package uploadservice

import (
	"context"
	"strconv"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// RenditionCollection stores source-hash/profile associations shared with media.
const RenditionCollection = "mediaRenditions"

// TrackSourceCollection associates reference-imported tracks with uploaded sources.
const TrackSourceCollection = "mediaTrackSources"

// CheckCacheCapacity runs against the same snapshot used to publish ready bytes.
// Bytes have already been staged, so the free-space check reserves only the
// configured minimum. A ready entry is charged once, even across profiles.
func CheckCacheCapacity(ctx context.Context, snap repository.Snapshot, asset api.Asset, freeSpace func(context.Context) (int64, error)) error {
	settings, _, e := read[api.Settings](snap, storage.Settings, storage.SingletonID)
	if e != nil {
		return e
	}
	entry, has, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, asset.AssetId)
	if e != nil {
		return e
	}
	if has && entry.State == "ready" {
		return snap.Err()
	}
	parse := func(s string) (uint64, error) {
		if s == "" {
			return 0, nil
		}
		return strconv.ParseUint(s, 10, 64)
	}
	size, se := parse(asset.ByteSize)
	quota, qe := parse(settings.Cache.QuotaBytes)
	minimum, me := parse(settings.Cache.MinimumFreeBytes)
	if se != nil || qe != nil || me != nil {
		return apicore.InternalError()
	}
	var used uint64
	for after := ""; ; {
		rows, next := snap.List(storage.CacheEntries, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			v, _, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, row.ID)
			if e != nil {
				return e
			}
			if v.State == "ready" {
				n, e := parse(v.ByteSize)
				if e != nil || used > ^uint64(0)-n {
					return apicore.InternalError()
				}
				used += n
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	if used > ^uint64(0)-size || quota > 0 && (used > quota || size > quota-used) {
		return apicore.InsufficientStorage()
	}
	if freeSpace != nil {
		free, e := freeSpace(ctx)
		if e != nil {
			return failure(e)
		}
		if free < 0 || uint64(free) < minimum {
			return apicore.InsufficientStorage()
		}
	}
	return snap.Err()
}
