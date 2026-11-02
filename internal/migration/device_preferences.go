package migration

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type DevicePreferenceResult struct {
	Defaults apitypes.LegacyDevicePreferenceImport `json:"defaults"`
	Revision string                                `json:"revision"`
}

// ImportDevicePreferences is the one-time import seam for native UserDefaults.
// The caller must authenticate the target device and enforce the cutover window.
// Old TV control credentials are never accepted by this typed input.
func ImportDevicePreferences(ctx context.Context, repo repository.Repository, input apitypes.LegacyDevicePreferenceImport) (*DevicePreferenceResult, error) {
	if input.MigrationId == "" || input.TargetDeviceId == "" {
		return nil, errors.New("preference import requires migration and target IDs")
	}
	if input.DefaultRepeat != "off" && input.DefaultRepeat != "all" && input.DefaultRepeat != "one" {
		return nil, errors.New("invalid preference repeat mode")
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer snapshot.Close()

	key := "migration:devicePreferences:" + input.TargetDeviceId
	if receipt, ok := snapshot.Receipt(key); ok {
		var result DevicePreferenceResult
		if err = json.Unmarshal(receipt.Response, &result); err != nil {
			return nil, err
		}
		if err = snapshot.Err(); err != nil {
			return nil, err
		}
		return &result, nil
	}
	result := &DevicePreferenceResult{Defaults: input}
	var entities []repository.EntityChange
	var logs []repository.ChangeLogEntry
	if existing, ok := snapshot.Get(storage.DevicePlaybackDefaults, input.TargetDeviceId); ok {
		if err = json.Unmarshal(existing, &result.Defaults); err != nil {
			return nil, err
		}
	} else {
		value := encode(input)
		entities = []repository.EntityChange{{Collection: storage.DevicePlaybackDefaults, ID: input.TargetDeviceId, Value: value}}
		logs = []repository.ChangeLogEntry{{Collection: storage.DevicePlaybackDefaults, ID: input.TargetDeviceId, Value: value}}
	}
	if err = snapshot.Err(); err != nil {
		return nil, err
	}
	revision, err := strconv.ParseUint(snapshot.Revision(), 10, 64)
	if err != nil || revision == ^uint64(0) {
		return nil, errors.New("invalid or exhausted repository revision")
	}
	result.Revision = strconv.FormatUint(revision+1, 10)
	commit, err := repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: snapshot.Revision(), Entities: entities, ChangeLog: logs, Receipts: []repository.Receipt{{Key: key, Response: encode(result)}}})
	if err != nil {
		return nil, err
	}
	result.Revision = commit.Revision
	return result, nil
}
