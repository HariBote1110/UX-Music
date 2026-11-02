package loudnessjobs

import (
	"context"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// RepositoryLoudness supplies the playback core with committed Track loudness.
// File hashing also handles tracks which do not yet have an Asset descriptor.
type RepositoryLoudness struct{ Repository repository.Repository }

func (s RepositoryLoudness) IntegratedLoudness(ctx context.Context, id api.TrackId) (float64, bool, error) {
	snap, e := s.Repository.Snapshot(ctx)
	if e != nil {
		return 0, false, publicError(e)
	}
	defer snap.Close()
	tr, e := read[api.Track](snap, storage.Tracks, id)
	if e != nil {
		return 0, false, e
	}
	if tr.Loudness == nil {
		return 0, false, nil
	}
	loc, e := read[api.FileLocator](snap, storage.FileLocators, id)
	if e != nil {
		return 0, false, e
	}
	hash, _, e := fileHash(loc.Path)
	if e != nil {
		return 0, false, nil
	}
	for _, m := range *tr.Loudness {
		if m.Metric == "integratedLufs" && m.AssetHash == hash && finite(m.Value) {
			return m.Value, true, nil
		}
	}
	return 0, false, nil
}
