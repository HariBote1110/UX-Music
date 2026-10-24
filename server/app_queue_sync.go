package server

import (
	"context"
	"errors"
	"os"
	"sync"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

// Keep download and prefetch replaceable for offline queue tests.
var queueSyncDownload = func(a *App, deviceID, trackID string) (SyncPullResult, error) {
	// A foreground start must not race the prefetch writer's temporary file.
	ref := SyncTrackRef{SourceDeviceID: deviceID, SourceTrackID: trackID}
	q := a.ensureQueue()
	queueSyncPrefetchState.Lock()
	done := queueSyncPrefetchState.inflight[q][ref]
	queueSyncPrefetchState.Unlock()
	if done != nil {
		ctx := a.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		select {
		case <-done:
		case <-ctx.Done():
			return SyncPullResult{}, ctx.Err()
		}
	}
	if path := syncImportedTrackPath(deviceID, trackID); path != "" {
		return SyncPullResult{Skipped: 1, ImportedPaths: []string{path}}, nil
	}
	return a.DownloadSyncTrack(deviceID, trackID)
}

var queueSyncPrefetch = func(a *App, refs []SyncTrackRef) (SyncPullResult, error) {
	completed := func(ref SyncTrackRef) {
		queueSyncPrefetchState.Lock()
		defer queueSyncPrefetchState.Unlock()
		inflight := queueSyncPrefetchState.inflight[a.ensureQueue()]
		if done := inflight[ref]; done != nil {
			select {
			case <-done:
			default:
				close(done)
			}
		}
	}
	missing := make([]SyncTrackRef, 0, len(refs))
	for _, ref := range refs {
		if syncImportedTrackPath(ref.SourceDeviceID, ref.SourceTrackID) != "" {
			completed(ref)
		} else {
			missing = append(missing, ref)
		}
	}
	result, err := a.prefetchSyncTracks(missing, completed)
	result.Skipped += len(refs) - len(missing)
	return result, err
}

var queueSyncPrefetchState = struct {
	sync.Mutex
	inflight map[*playqueue.Queue]map[SyncTrackRef]chan struct{}
}{inflight: make(map[*playqueue.Queue]map[SyncTrackRef]chan struct{})}

func (a *App) startQueueItem(item playqueue.Item) error {
	q := a.ensureQueue()
	attempts := len(q.Snapshot().Items)
	if attempts == 0 {
		attempts = 1
	}
	for attempt := 0; attempt < attempts; attempt++ {
		if item.SyncSourceDeviceID != "" || item.SyncSourceTrackID != "" {
			original := item
			a.emit("sync-track-download", map[string]interface{}{"songId": original.ID, "title": original.Title, "state": "started"})
			result, err := queueSyncDownload(a, original.SyncSourceDeviceID, original.SyncSourceTrackID)
			if err == nil {
				item, err = resolveQueueSyncLocalSong(original, result)
			}
			if err != nil {
				a.emit("sync-track-download", map[string]interface{}{"songId": original.ID, "title": original.Title, "state": "failed", "error": err.Error()})
				a.emit("show-notification", "同期元からダウンロードできなかったため、次の曲へ進みます。")
				current, ok := q.CurrentItem()
				if !ok || current != original {
					return nil
				}
				a.emitQueueAdvanced(original.ID, "finished")
				if attempt+1 == attempts {
					break
				}
				item, ok = q.AdvanceAfterFailure()
				a.emitQueueState()
				if !ok {
					_ = a.AudioStop()
					return nil
				}
				continue
			}
			replaced := q.ReplaceCurrentItem(original, item)
			if replaced {
				a.emitQueueState()
			}
			a.emit("sync-track-download", map[string]interface{}{"songId": original.ID, "title": original.Title, "state": "done", "localSongId": item.ID})
			a.LoadLibrary()
			if !replaced {
				return nil
			}
		}
		if err := a.startResolvedQueueItem(item); err != nil {
			return err
		}
		a.prefetchQueueSyncTracks()
		return nil
	}
	q.ClearCurrent()
	a.emitQueueState()
	_ = a.AudioStop()
	return nil
}

func resolveQueueSyncLocalSong(remote playqueue.Item, result SyncPullResult) (playqueue.Item, error) {
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return playqueue.Item{}, err
	}
	paths := make(map[string]bool, len(result.ImportedPaths))
	for _, path := range result.ImportedPaths {
		paths[path] = true
	}
	track, _, _ := syncRemoteCatalogTrack(remote.SyncSourceDeviceID, remote.SyncSourceTrackID)
	matchKey := ""
	if track != nil {
		matchKey = syncSongMatchKey(track)
	}
	bestRank := 0
	var bestSong map[string]interface{}
	for _, raw := range library {
		song, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		path := syncTrackString(song, "path")
		sourceMatches := syncTrackString(song, "syncSourceDeviceId") == remote.SyncSourceDeviceID && syncTrackString(song, "syncSourceTrackId") == remote.SyncSourceTrackID
		rank := 0
		switch {
		case paths[path]:
			rank = 3
		case sourceMatches:
			rank = 2
		case matchKey != "" && syncSongMatchKey(song) == matchKey:
			rank = 1
		}
		if rank <= bestRank {
			continue
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		bestRank, bestSong = rank, song
		if rank == 3 {
			break
		}
	}
	if bestSong == nil {
		return playqueue.Item{}, errors.New("downloaded sync track was not found in the local library")
	}
	local := cloneSyncMap(bestSong)
	local["syncAvailability"] = "local"
	local["type"] = "local"
	return songMapToQueueItem(local), nil
}

func (a *App) prefetchQueueSyncTracks() {
	q := a.ensureQueue()
	state := q.Snapshot()
	if state.Index < 0 {
		return
	}
	refs := make([]SyncTrackRef, 0, 3)
	seen := map[SyncTrackRef]bool{}
	upcoming := 0
	queueSyncPrefetchState.Lock()
	inflight := queueSyncPrefetchState.inflight[q]
	for _, item := range state.Items[state.Index+1:] {
		if item.SyncSourceDeviceID == "" || item.SyncSourceTrackID == "" {
			continue
		}
		ref := SyncTrackRef{SourceDeviceID: item.SyncSourceDeviceID, SourceTrackID: item.SyncSourceTrackID}
		upcoming++
		// Match the renderer's three-item window before deduplicating requests.
		if !seen[ref] && inflight[ref] == nil {
			refs = append(refs, ref)
		}
		seen[ref] = true
		if upcoming == 3 {
			break
		}
	}
	if len(refs) == 0 {
		queueSyncPrefetchState.Unlock()
		return
	}
	if inflight == nil {
		inflight = map[SyncTrackRef]chan struct{}{}
		queueSyncPrefetchState.inflight[q] = inflight
	}
	pending := make(map[SyncTrackRef]chan struct{}, len(refs))
	for _, ref := range refs {
		done := make(chan struct{})
		inflight[ref], pending[ref] = done, done
	}
	queueSyncPrefetchState.Unlock()
	go func() {
		defer func() {
			queueSyncPrefetchState.Lock()
			defer queueSyncPrefetchState.Unlock()
			for ref, done := range pending {
				if inflight[ref] == done {
					select {
					case <-done:
					default:
						close(done)
					}
					delete(inflight, ref)
				}
			}
			if len(inflight) == 0 {
				delete(queueSyncPrefetchState.inflight, q)
			}
		}()
		_, _ = queueSyncPrefetch(a, refs)
	}()
}
