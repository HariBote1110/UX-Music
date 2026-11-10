package application

import (
	"encoding/json"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// TrackStatisticsIndex maps track IDs to their stored TrackStatistics rows.
type TrackStatisticsIndex map[string]apitypes.TrackStatistics

// ReadTrackStatistics returns the stored statistics row for id. The embedded value
// in the Track row is only a fallback for tracks without such a row.
func ReadTrackStatistics(snap repository.Snapshot, id string) (apitypes.TrackStatistics, bool, error) {
	var stat apitypes.TrackStatistics
	raw, ok := snap.Get(storage.TrackStatistics, id)
	if err := snap.Err(); err != nil {
		return stat, false, err
	}
	if !ok {
		return stat, false, nil
	}
	return stat, true, json.Unmarshal(raw, &stat)
}

// ReadTrackStatisticsIndex reads the whole statistics collection from one snapshot,
// so a list projection needs no per-track reads.
func ReadTrackStatisticsIndex(snap repository.Snapshot) (TrackStatisticsIndex, error) {
	index := TrackStatisticsIndex{}
	after := ""
	for {
		entities, next := snap.List(storage.TrackStatistics, repository.ListOptions{After: after, Limit: 1000})
		for _, entity := range entities {
			var stat apitypes.TrackStatistics
			if err := json.Unmarshal(entity.Value, &stat); err != nil {
				return nil, err
			}
			index[entity.ID] = stat
		}
		if err := snap.Err(); err != nil {
			return nil, err
		}
		if next == "" {
			return index, nil
		}
		after = next
	}
}

// Overlay replaces the embedded statistics of each track that has a stored row.
// Tracks without a row keep their embedded value.
func (index TrackStatisticsIndex) Overlay(tracks []apitypes.Track) {
	for i := range tracks {
		if stat, ok := index[tracks[i].Id]; ok {
			tracks[i].Statistics = stat
		}
	}
}
