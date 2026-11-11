package server

import (
	"context"
	"encoding/json"
	"fmt"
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

// recordLegacyPlay records one counted play of the track at path as a contract
// observation. It is shaped like the host engine's report (the host device is
// the origin, the deviceSequence comes from nextObservationSequence) and goes
// through the playback service's public append operation. The start of a play
// is recorded with finishReason "unknown", as the migration does for plays it
// cannot prove finished.
func (r *APIRuntime) recordLegacyPlay(path string, at time.Time) error {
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
	observation := api.PlayObservation{ObservationId: "obs_" + uuid.NewString(), OriginDeviceId: r.hostDeviceID, DeviceSequence: sequence, TrackId: trackID, OccurredAt: at, ElapsedMilliseconds: 0, FinishReason: api.PlayObservationFinishReasonUnknown}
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
