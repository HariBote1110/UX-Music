package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"ux-music-sidecar/internal/migration"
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
		if settings == nil {
			settings = map[string]json.RawMessage{}
		}
		var playback map[string]json.RawMessage
		if err = json.Unmarshal(settings["playback"], &playback); err != nil {
			return err
		}
		if playback == nil {
			playback = map[string]json.RawMessage{}
		}
		var equaliser map[string]json.RawMessage
		if err = json.Unmarshal(playback["equaliser"], &equaliser); err != nil {
			return err
		}
		if equaliser == nil {
			// A stored JSON null unmarshals to a nil map without error;
			// assigning preampDb into it below would panic.
			equaliser = map[string]json.RawMessage{}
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

// migrateLegacyEqualiser imports the legacy `equalizer` setting into the contract equaliser. It runs only while the
// contract equaliser has no bands, so a second start finds nothing to do, as migrateEqualiserPreamp does. A malformed
// legacy value is logged and skipped; it never fails start-up.
func migrateLegacyEqualiser(ctx context.Context, repo repository.Repository) error {
	// A completed legacy migration owns the equaliser; importing again could overwrite its value.
	if marked, err := hasMigrationMarker(ctx, repo); err != nil || marked {
		return err
	}
	for {
		snap, err := repo.Snapshot(ctx)
		if err != nil {
			return err
		}
		raw, ok := snap.Get(storage.Settings, storage.SingletonID)
		legacyRaw, legacyOK := snap.Get(storage.Legacy, "settings")
		revision := snap.Revision()
		err = errors.Join(snap.Err(), snap.Close())
		if err != nil {
			return err
		}
		if !ok || !legacyOK {
			return nil
		}
		next, found, err := convertLegacyEqualiser(raw, legacyRaw)
		if err != nil {
			slog.Warn("legacy equaliser migration skipped", "error", err)
			return nil
		}
		if !found {
			return nil
		}
		_, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: next}}, ChangeLog: []repository.ChangeLogEntry{{Collection: storage.Settings, ID: storage.SingletonID, Value: next}}})
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		return err
	}
}

// convertLegacyEqualiser returns the contract Settings with the legacy equaliser written in. found is false when
// there is nothing to import: the legacy setting is absent or the contract already has bands.
func convertLegacyEqualiser(raw, legacyRaw json.RawMessage) (next json.RawMessage, found bool, err error) {
	var legacy struct {
		Equalizer *struct {
			Active *bool     `json:"active"`
			Preamp *float64  `json:"preamp"`
			Bands  []float64 `json:"bands"`
			Bass   float64   `json:"bass"`
			Mid    float64   `json:"mid"`
			Treble float64   `json:"treble"`
		} `json:"equalizer"`
	}
	if err = json.Unmarshal(legacyRaw, &legacy); err != nil {
		return nil, false, err
	}
	if legacy.Equalizer == nil {
		return nil, false, nil
	}
	if legacy.Equalizer.Active == nil {
		return nil, false, errors.New("legacy equalizer has no boolean active flag")
	}
	var settings map[string]json.RawMessage
	if err = json.Unmarshal(raw, &settings); err != nil {
		return nil, false, err
	}
	var playback map[string]json.RawMessage
	if settings["playback"] != nil {
		if err = json.Unmarshal(settings["playback"], &playback); err != nil {
			return nil, false, err
		}
	}
	if playback == nil {
		playback = map[string]json.RawMessage{}
	}
	var current struct {
		Bands []json.RawMessage `json:"bands"`
	}
	if playback["equaliser"] != nil {
		if err = json.Unmarshal(playback["equaliser"], &current); err != nil {
			return nil, false, err
		}
	}
	if len(current.Bands) > 0 {
		return nil, false, nil
	}
	var preamp float64
	if legacy.Equalizer.Preamp != nil {
		preamp = *legacy.Equalizer.Preamp
	}
	legacyEq := legacy.Equalizer
	equaliser := migration.ContractEqualiser(migration.LegacyEqualiser{Active: *legacyEq.Active, Preamp: preamp, Bands: legacyEq.Bands, Bass: legacyEq.Bass, Mid: legacyEq.Mid, Treble: legacyEq.Treble})
	if playback["equaliser"], err = json.Marshal(equaliser); err != nil {
		return nil, false, err
	}
	if settings["playback"], err = json.Marshal(playback); err != nil {
		return nil, false, err
	}
	if next, err = json.Marshal(settings); err != nil {
		return nil, false, err
	}
	return next, true, nil
}
