package server

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func commitEqualiserFixture(t *testing.T, ctx context.Context, repo repository.Repository, contractBands []any, legacy string) {
	t.Helper()
	settings := map[string]any{"playback": map[string]any{"equaliser": map[string]any{"enabled": false, "preampDb": 0, "bands": contractBands}}}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	entities := []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}
	if legacy != "" {
		entities = append(entities, repository.EntityChange{Collection: storage.Legacy, ID: "settings", Value: []byte(legacy)})
	}
	if _, err = repo.Commit(ctx, repository.CommitRequest{Entities: entities}); err != nil {
		t.Fatal(err)
	}
}

func contractEqualiser(t *testing.T, ctx context.Context, repo repository.Repository) (map[string]any, string) {
	t.Helper()
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := snap.Get(storage.Settings, storage.SingletonID)
	revision := snap.Revision()
	if err := snap.Close(); err != nil || !ok {
		t.Fatalf("settings err=%v ok=%t", err, ok)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	return settings["playback"].(map[string]any)["equaliser"].(map[string]any), revision
}

func openEqualiserRepo(t *testing.T) repository.Repository {
	t.Helper()
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	return repo
}

func TestMigrateLegacyEqualiserTenBandsExact(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	commitEqualiserFixture(t, ctx, repo, []any{}, `{"equalizer":{"active":true,"preamp":-3,"bands":[1,2,3,4,5,6,7,8,9,10]}}`)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	eq, _ := contractEqualiser(t, ctx, repo)
	bands := eq["bands"].([]any)
	if eq["enabled"] != true || eq["preampDb"] != float64(-3) || len(bands) != 10 {
		t.Fatalf("equaliser=%v", eq)
	}
	if bands[0].(map[string]any)["frequencyHz"] != float64(31) || bands[9].(map[string]any)["gainDb"] != float64(10) {
		t.Fatalf("bands=%v", bands)
	}
}

func TestMigrateLegacyEqualiserSimpleControlsFold(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	commitEqualiserFixture(t, ctx, repo, []any{}, `{"equalizer":{"active":false,"preamp":0,"bass":3,"mid":-1.5,"treble":0.5}}`)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	eq, _ := contractEqualiser(t, ctx, repo)
	want := []float64{3, 3, 1.5, -0.75, -1.5, -1.5, -0.75, 0.25, 0.5, 0.5}
	for i, band := range eq["bands"].([]any) {
		if got := band.(map[string]any)["gainDb"]; got != want[i] {
			t.Fatalf("band %d=%v want %v", i, got, want[i])
		}
	}
}

func TestMigrateLegacyEqualiserSimpleControlsAddToBands(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	commitEqualiserFixture(t, ctx, repo, []any{}, `{"equalizer":{"active":true,"preamp":0,"bands":[1,2,3,4,5,6,7,8,9,10],"bass":2,"mid":4,"treble":6}}`)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	eq, _ := contractEqualiser(t, ctx, repo)
	want := []float64{3, 4, 4, 6, 9, 10, 9, 11, 15, 16}
	for i, band := range eq["bands"].([]any) {
		if got := band.(map[string]any)["gainDb"]; got != want[i] {
			t.Fatalf("band %d=%v want %v", i, got, want[i])
		}
	}
}

func TestMigrateLegacyEqualiserClampsPreamp(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	commitEqualiserFixture(t, ctx, repo, []any{}, `{"equalizer":{"active":true,"preamp":500,"bands":[]}}`)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if eq, _ := contractEqualiser(t, ctx, repo); eq["preampDb"] != float64(24) {
		t.Fatalf("preampDb=%v want 24", eq["preampDb"])
	}
}

func TestMigrateLegacyEqualiserSkipsMalformedWithoutError(t *testing.T) {
	ctx := context.Background()
	for _, legacy := range []string{
		`{"equalizer":NaN}`,
		`{"equalizer":{"active":true,"preamp":1e999,"bands":[1]}}`,
		`{"equalizer":{"active":"yes","bands":[1]}}`,
		`{"equalizer":[1,2,3]}`,
		`{"equalizer":{"active":true,"bass":"loud"}}`,
	} {
		repo := openEqualiserRepo(t)
		commitEqualiserFixture(t, ctx, repo, []any{}, legacy)
		_, before := contractEqualiser(t, ctx, repo)
		if err := migrateLegacyEqualiser(ctx, repo); err != nil {
			t.Fatalf("%s: start-up must not fail: %v", legacy, err)
		}
		eq, after := contractEqualiser(t, ctx, repo)
		if len(eq["bands"].([]any)) != 0 || before != after {
			t.Fatalf("%s: malformed value must leave settings untouched: %v", legacy, eq)
		}
	}
}

func TestMigrateLegacyEqualiserSecondStartChangesNothing(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	commitEqualiserFixture(t, ctx, repo, []any{}, `{"equalizer":{"active":true,"preamp":2,"bands":[1,1,1,1,1,1,1,1,1,1]}}`)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	first, firstRevision := contractEqualiser(t, ctx, repo)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	second, secondRevision := contractEqualiser(t, ctx, repo)
	if !reflect.DeepEqual(first, second) || firstRevision != secondRevision {
		t.Fatalf("second start changed settings: rev %s -> %s", firstRevision, secondRevision)
	}
}

func TestMigrateLegacyEqualiserIgnoredWhenContractHasBands(t *testing.T) {
	ctx := context.Background()
	repo := openEqualiserRepo(t)
	contractBands := []any{map[string]any{"frequencyHz": 31, "gainDb": -6, "q": 1}}
	commitEqualiserFixture(t, ctx, repo, contractBands, `{"equalizer":{"active":true,"preamp":2,"bands":[9,9,9,9,9,9,9,9,9,9]}}`)
	eq0, before := contractEqualiser(t, ctx, repo)
	if err := migrateLegacyEqualiser(ctx, repo); err != nil {
		t.Fatal(err)
	}
	eq, after := contractEqualiser(t, ctx, repo)
	if before != after || !reflect.DeepEqual(eq0, eq) {
		t.Fatalf("legacy must be ignored once the contract has bands: %v", eq)
	}
}
