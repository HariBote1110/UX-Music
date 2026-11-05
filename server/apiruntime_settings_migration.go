package server

import (
	"context"
	"encoding/json"
	"errors"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Migrate the stored singleton before any service validates the new contract.
func migrateEqualiserPreamp(ctx context.Context, repo repository.Repository) error {
	for {
		snap, err := repo.Snapshot(ctx)
		if err != nil {
			return err
		}
		raw, ok := snap.Get(storage.Settings, storage.SingletonID)
		revision := snap.Revision()
		err = errors.Join(snap.Err(), snap.Close())
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		var settings map[string]json.RawMessage
		if err = json.Unmarshal(raw, &settings); err != nil {
			return err
		}
		var playback map[string]json.RawMessage
		if err = json.Unmarshal(settings["playback"], &playback); err != nil {
			return err
		}
		var equaliser map[string]json.RawMessage
		if err = json.Unmarshal(playback["equaliser"], &equaliser); err != nil {
			return err
		}
		if _, ok = equaliser["preampDb"]; ok {
			return nil
		}
		equaliser["preampDb"] = json.RawMessage("0")
		playback["equaliser"], err = json.Marshal(equaliser)
		if err != nil {
			return err
		}
		settings["playback"], err = json.Marshal(playback)
		if err != nil {
			return err
		}
		raw, err = json.Marshal(settings)
		if err != nil {
			return err
		}
		_, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}, ChangeLog: []repository.ChangeLogEntry{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}})
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		return err
	}
}
