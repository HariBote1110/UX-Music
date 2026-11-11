package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
)

// legacyPlayCountHistoryLimit matches the history cap the legacy playcounts store kept.
const legacyPlayCountHistoryLimit = 100

// legacyPlayMu serialises deviceSequence allocation with the append of a play
// recorded from the legacy queue path, so two plays cannot take the same sequence.
var legacyPlayMu sync.Mutex

// nextObservationSequence returns the next deviceSequence for observations the
// host device originates. The host engine and the legacy queue path share it;
// receipts are permanent, so the sequence continues from the stored maximum.
func (r *APIRuntime) nextObservationSequence(ctx context.Context) (string, error) {
	snap, err := r.repo.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	defer snap.Close()
	prefix := r.hostDeviceID + "/"
	after := prefix
	var maximum uint64
	for {
		records, next := snap.List(storage.ObservationReceipts, repository.ListOptions{After: after, Limit: 200})
		finished := false
		for _, record := range records {
			if !strings.HasPrefix(record.ID, prefix) {
				finished = true
				break
			}
			var receipt api.ObservationReceiptRecord
			if err = json.Unmarshal(record.Value, &receipt); err != nil {
				return "", err
			}
			sequence, err := strconv.ParseUint(receipt.DeviceSequence, 10, 64)
			if err != nil {
				return "", err
			}
			maximum = max(maximum, sequence)
		}
		if next == "" || finished {
			break
		}
		after = next
	}
	if err = snap.Err(); err != nil {
		return "", err
	}
	if maximum == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(maximum+1, 10), nil
}

// legacyPlayState is the one play the legacy Go player is sounding for the
// queue and that is not yet recorded. It is recorded once, when it ends, is
// replaced, or is stopped (closeLegacyPlay).
type legacyPlayState struct {
	sync.Mutex
	open bool
	path string
}

// legacyPlaySnapshot reads the legacy player's position and length. It is a
// seam so tests can set the elapsed time without an audio device.
var legacyPlaySnapshot = func(a *App) audio.PlaybackSnapshot {
	if a == nil || a.audioPlayer == nil {
		return audio.PlaybackSnapshot{}
	}
	return a.audioPlayer.Snapshot()
}

// beginLegacyPlay opens the play of the track at path. Nothing is written until
// the play ends. While the host engine is attached it opens nothing, because the
// engine reports its own plays. A play still open when this one begins was
// replaced, so it is discarded.
func (a *App) beginLegacyPlay(path string) {
	if a == nil || a.apiRuntime == nil || a.apiRuntime.host != nil || path == "" {
		return
	}
	a.discardLegacyPlay()
	a.legacyPlay.Lock()
	a.legacyPlay.open = true
	a.legacyPlay.path = path
	a.legacyPlay.Unlock()
}

// endLegacyPlay records the open play as a natural end, the only counted play on
// this path (the host engine reports the same). The elapsed time is the length
// or the position, whichever is larger, as the host engine's finish takes it.
func (a *App) endLegacyPlay() {
	path, ok := a.takeLegacyPlay()
	if !ok {
		return
	}
	snapshot := legacyPlaySnapshot(a)
	elapsed := math.Max(snapshot.Position, snapshot.Duration)
	if err := a.apiRuntime.recordLegacyPlay(path, elapsed, api.PlayObservationFinishReasonEnded, time.Now()); err != nil {
		fmt.Printf("[Wails] play not recorded for %s: %v\n", path, err)
		return
	}
	a.emitContractPlayCounts()
}

// discardLegacyPlay drops the open play without recording it. A play that is
// skipped, replaced or stopped is not a counted play on this path.
func (a *App) discardLegacyPlay() {
	a.takeLegacyPlay()
}

// takeLegacyPlay clears the open play and returns its path.
func (a *App) takeLegacyPlay() (string, bool) {
	if a == nil || a.apiRuntime == nil {
		return "", false
	}
	a.legacyPlay.Lock()
	defer a.legacyPlay.Unlock()
	if !a.legacyPlay.open {
		return "", false
	}
	path := a.legacyPlay.path
	a.legacyPlay.open = false
	a.legacyPlay.path = ""
	return path, true
}

// recordLegacyPlay records one play of the track at path as a contract
// observation. It is shaped like the host engine's report (the host device is
// the origin, the deviceSequence comes from nextObservationSequence) and goes
// through the playback service's public append operation, which decides whether
// the play counts.
func (r *APIRuntime) recordLegacyPlay(path string, elapsedSeconds float64, reason api.PlayObservationFinishReason, at time.Time) error {
	legacyPlayMu.Lock()
	defer legacyPlayMu.Unlock()
	trackID, ok, err := r.contractTrackIDForPath(path)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no contract track for %s", path)
	}
	sequence, err := r.nextObservationSequence(r.ctx)
	if err != nil {
		return err
	}
	observation := api.PlayObservation{ObservationId: "obs_" + uuid.NewString(), OriginDeviceId: r.hostDeviceID, DeviceSequence: sequence, TrackId: trackID, OccurredAt: at, ElapsedMilliseconds: int(elapsedSeconds * 1000), FinishReason: reason}
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "legacy_play_" + uuid.NewString()}
	ack, err := r.Playback.AppendPlayObservations(r.ctx, caller, api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: []api.PlayObservation{observation}}})
	if err != nil {
		return err
	}
	if len(ack.Receipts) != 1 || ack.Receipts[0].Status != "applied" {
		return fmt.Errorf("play observation %s was not applied", observation.ObservationId)
	}
	return nil
}

// contractTrackIDForPath returns the contract track whose file locator names path.
func (r *APIRuntime) contractTrackIDForPath(path string) (string, bool, error) {
	snap, err := r.repo.Snapshot(r.ctx)
	if err != nil {
		return "", false, err
	}
	defer snap.Close()
	after := ""
	for {
		rows, next := snap.List(storage.FileLocators, repository.ListOptions{After: after, Limit: 1000})
		for _, row := range rows {
			var locator api.FileLocator
			if err = json.Unmarshal(row.Value, &locator); err != nil {
				return "", false, err
			}
			if locator.Path == path {
				return row.ID, true, nil
			}
		}
		if err = snap.Err(); err != nil {
			return "", false, err
		}
		if next == "" {
			return "", false, nil
		}
		after = next
	}
}

// contractPlayCounts builds the legacy playcounts map, {path: {count,
// totalDuration, history}}, from contract statistics and the history stream.
// count is the track's playCount (migration base plus counted observations),
// history holds the RFC3339 times of its counted and base-covered plays, capped
// at legacyPlayCountHistoryLimit. Tracks without a file locator have no legacy
// path and are left out.
func (r *APIRuntime) contractPlayCounts() (map[string]interface{}, error) {
	out := map[string]interface{}{}
	snap, err := r.repo.Snapshot(r.ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	paths := map[string]string{}
	after := ""
	for {
		rows, next := snap.List(storage.FileLocators, repository.ListOptions{After: after, Limit: 1000})
		for _, row := range rows {
			var locator api.FileLocator
			if err = json.Unmarshal(row.Value, &locator); err != nil {
				return nil, err
			}
			paths[row.ID] = locator.Path
		}
		if err = snap.Err(); err != nil {
			return nil, err
		}
		if next == "" {
			break
		}
		after = next
	}
	stats, err := application.ReadTrackStatisticsIndex(snap)
	if err != nil {
		return nil, err
	}
	history := map[string][]string{}
	cursor := ""
	for {
		entries, next := snap.ScanStream(storage.HistoryStream, cursor, 1000)
		for _, entry := range entries {
			var play api.PlayHistoryEntry
			if err = json.Unmarshal(entry.Value, &play); err != nil {
				return nil, err
			}
			if play.CountContribution != "counted" && play.CountContribution != "baseCovered" {
				continue
			}
			trackID := play.Observation.TrackId
			history[trackID] = append(history[trackID], play.Observation.OccurredAt.Format(time.RFC3339))
		}
		if err = snap.Err(); err != nil {
			return nil, err
		}
		if next == "" {
			break
		}
		cursor = next
	}
	for trackID, stat := range stats {
		path, ok := paths[trackID]
		if !ok {
			continue
		}
		count, err := strconv.ParseUint(string(stat.PlayCount), 10, 64)
		if err != nil {
			return nil, err
		}
		plays := history[trackID]
		if count == 0 && len(plays) == 0 {
			continue
		}
		if len(plays) > legacyPlayCountHistoryLimit {
			plays = plays[len(plays)-legacyPlayCountHistoryLimit:]
		}
		list := make([]interface{}, 0, len(plays))
		for _, at := range plays {
			list = append(list, at)
		}
		out[path] = map[string]interface{}{"count": float64(count), "totalDuration": 0.0, "history": list}
	}
	return out, nil
}

// playCountsForLegacyReaders returns the legacy playcounts shape read from the
// contract. It is empty when the runtime is not running.
func (a *App) playCountsForLegacyReaders() map[string]interface{} {
	if a == nil || a.apiRuntime == nil {
		return map[string]interface{}{}
	}
	counts, err := a.apiRuntime.contractPlayCounts()
	if err != nil {
		fmt.Printf("[Wails] play counts read failed: %v\n", err)
		return map[string]interface{}{}
	}
	return counts
}

// emitContractPlayCounts sends play-counts-updated after a recorded play, with a payload read from the contract.
func (a *App) emitContractPlayCounts() {
	if a == nil || a.ctx == nil {
		return
	}
	a.emit("play-counts-updated", a.playCountsForLegacyReaders())
}
