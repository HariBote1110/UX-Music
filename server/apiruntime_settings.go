package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"sync"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Serialise singleton mutations across runtimes as well as across ports.
// Repository ExpectedRevision still protects against legacy and job commits.
var runtimeMutationMu sync.Mutex

// Kept in step with migration.defaultSettings, which is not exported.
func runtimeDefaultSettings() apitypes.Settings {
	return apitypes.Settings{Revision: "0",
		Playback: apitypes.PlaybackSettings{DefaultRepeat: "off", DefaultVolume: 1, TargetLufs: -18, SelectionPolicy: "normal", Equaliser: apitypes.Equaliser{Bands: []apitypes.EqualiserBand{}}},
		Library:  apitypes.LibrarySettings{ScanPolicy: "manual", ImportPolicy: "copy"},
		Import:   apitypes.ImportSettings{CdRipMode: "secure", DiscEncoding: apitypes.DiscEncoding{Format: "flac"}},
		Cache:    apitypes.CachePolicy{MinimumFreeBytes: "0", QuotaBytes: "0", EvictionPolicy: "manual", PreferredProfile: "original"},
		Platform: apitypes.PlatformSettings{HiddenOutputIds: []string{}}}
}

type settingsDefaultRepository struct{ repository.Repository }

func (r settingsDefaultRepository) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	s, e := r.Repository.Snapshot(ctx)
	if e != nil {
		return nil, e
	}
	return settingsDefaultSnapshot{s}, nil
}

type settingsDefaultSnapshot struct{ repository.Snapshot }

func (s settingsDefaultSnapshot) Get(collection, id string) ([]byte, bool) {
	raw, ok := s.Snapshot.Get(collection, id)
	if !ok && s.Err() == nil && collection == storage.Settings && id == storage.SingletonID {
		raw, _ = json.Marshal(runtimeDefaultSettings())
		return raw, true
	}
	return raw, ok
}

type runtimeSettings struct{ repo repository.Repository }

func (s *runtimeSettings) GetSettings(ctx context.Context, _ application.Caller, _ apitypes.GetSettingsRequest) (apitypes.Settings, error) {
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return apitypes.Settings{}, err
	}
	defer snap.Close()
	return readRuntimeSettings(snap)
}
func readRuntimeSettings(snap repository.Snapshot) (apitypes.Settings, error) {
	raw, ok := snap.Get(storage.Settings, storage.SingletonID)
	v := runtimeDefaultSettings()
	if err := snap.Err(); err != nil {
		return v, err
	}
	if ok {
		if err := json.Unmarshal(raw, &v); err != nil {
			return v, err
		}
	}
	return v, nil
}

type settingsReceipt struct {
	InputHash string            `json:"inputHash"`
	Response  apitypes.Settings `json:"response"`
}

func (s *runtimeSettings) UpdateSettings(ctx context.Context, caller application.Caller, q apitypes.UpdateSettingsRequest) (apitypes.Settings, error) {
	runtimeMutationMu.Lock()
	defer runtimeMutationMu.Unlock()
	raw, err := json.Marshal(q)
	if err != nil {
		return apitypes.Settings{}, err
	}
	digest := sha256.Sum256(raw)
	// SettingsPatch currently has no idempotencyKey: the explicit requestId is
	// the replay identity until P1-01 adds a dedicated contract field.
	keyRaw, _ := json.Marshal([]string{string(caller.Principal.Kind), caller.Principal.DeviceID, "updateSettings", caller.RequestID})
	keyHash := sha256.Sum256(keyRaw)
	key := "settings:" + hex.EncodeToString(keyHash[:])
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return apitypes.Settings{}, err
	}
	receipt, exists := snap.Receipt(key)
	v, readErr := readRuntimeSettings(snap)
	revision := snap.Revision()
	snap.Close()
	if readErr != nil {
		return v, readErr
	}
	if exists {
		var stored settingsReceipt
		if err = json.Unmarshal(receipt.Response, &stored); err != nil {
			return v, err
		}
		if stored.InputHash != hex.EncodeToString(digest[:]) {
			return v, apicore.PreconditionFailed()
		}
		return stored.Response, nil
	}
	if v.Revision != q.Body.ExpectedRevision {
		return v, &application.ConflictError{CurrentRevision: v.Revision}
	}
	if q.Body.Cache != nil && q.Body.Cache.ExpectedRevision != v.Revision {
		return v, &application.ConflictError{CurrentRevision: v.Revision}
	}
	if err = patchRuntimeSettings(&v, q.Body); err != nil {
		return v, err
	}
	number, err := strconv.ParseUint(revision, 10, 64)
	if err != nil || number == math.MaxUint64 {
		return v, apicore.ResourceBusy()
	}
	v.Revision = strconv.FormatUint(number+1, 10)
	value, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	response, err := json.Marshal(settingsReceipt{hex.EncodeToString(digest[:]), v})
	if err != nil {
		return v, err
	}
	_, err = s.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision,
		Entities:  []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: value}},
		ChangeLog: []repository.ChangeLogEntry{{Collection: storage.Settings, ID: storage.SingletonID, Value: value}},
		Receipts:  []repository.Receipt{{Key: key, Response: response}}})
	var conflict *repository.RevisionConflictError
	if errors.As(err, &conflict) {
		return v, &application.ConflictError{CurrentRevision: conflict.CurrentRevision}
	}
	return v, err
}

// Decode each generated Set/Clear union into its already typed destination.
func applySetting[T any](target *T, def T, patch any) error {
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	if string(raw) == "null" {
		return nil
	}
	var action struct {
		Kind  string          `json:"kind"`
		Value json.RawMessage `json:"value"`
	}
	if err = json.Unmarshal(raw, &action); err != nil {
		return err
	}
	switch action.Kind {
	case "clear":
		*target = def
		return nil
	case "set":
		return json.Unmarshal(action.Value, target)
	default:
		return apicore.InvalidRequest()
	}
}
func patchRuntimeSettings(v *apitypes.Settings, p apitypes.SettingsPatch) error {
	d := runtimeDefaultSettings()
	var failures []error
	if x := p.Playback; x != nil {
		failures = append(failures,
			applySetting(&v.Playback.DefaultRepeat, d.Playback.DefaultRepeat, x.DefaultRepeat),
			applySetting(&v.Playback.DefaultShuffle, d.Playback.DefaultShuffle, x.DefaultShuffle),
			applySetting(&v.Playback.DefaultVolume, d.Playback.DefaultVolume, x.DefaultVolume),
			applySetting(&v.Playback.Equaliser, d.Playback.Equaliser, x.Equaliser),
			applySetting(&v.Playback.LiveCorrection, d.Playback.LiveCorrection, x.LiveCorrection),
			applySetting(&v.Playback.Normalisation, d.Playback.Normalisation, x.Normalisation),
			applySetting(&v.Playback.SelectionPolicy, d.Playback.SelectionPolicy, x.SelectionPolicy),
			applySetting(&v.Playback.TargetLufs, d.Playback.TargetLufs, x.TargetLufs))
	}
	if x := p.Library; x != nil {
		failures = append(failures, applySetting(&v.Library.ScanPolicy, d.Library.ScanPolicy, x.ScanPolicy), applySetting(&v.Library.ImportPolicy, d.Library.ImportPolicy, x.ImportPolicy))
	}
	if x := p.Import; x != nil {
		failures = append(failures, applySetting(&v.Import.CdRipMode, d.Import.CdRipMode, x.CdRipMode), applySetting(&v.Import.DiscEncoding, d.Import.DiscEncoding, x.DiscEncoding))
	}
	if x := p.Cache; x != nil {
		failures = append(failures, applySetting(&v.Cache.EvictionPolicy, d.Cache.EvictionPolicy, x.EvictionPolicy), applySetting(&v.Cache.MinimumFreeBytes, d.Cache.MinimumFreeBytes, x.MinimumFreeBytes), applySetting(&v.Cache.PreferredProfile, d.Cache.PreferredProfile, x.PreferredProfile), applySetting(&v.Cache.QuotaBytes, d.Cache.QuotaBytes, x.QuotaBytes))
	}
	if x := p.Platform; x != nil {
		failures = append(failures, applySetting(&v.Platform.HiddenOutputIds, d.Platform.HiddenOutputIds, x.HiddenOutputIds), applySetting(&v.Platform.PreferredOutputId, d.Platform.PreferredOutputId, x.PreferredOutputId))
	}
	return errors.Join(failures...)
}
