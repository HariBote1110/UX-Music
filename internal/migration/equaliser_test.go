package migration

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func TestContractEqualiserTenBandsMapExactly(t *testing.T) {
	gains := []float64{1, -2, 3, -4, 5, -6, 7, -8, 9, -10}
	got := ContractEqualiser(LegacyEqualiser{Active: true, Preamp: 2.5, Bands: gains})
	if !got.Enabled || got.PreampDb != 2.5 || len(got.Bands) != 10 {
		t.Fatalf("equaliser=%+v", got)
	}
	frequencies := []float64{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}
	for i, band := range got.Bands {
		if band.FrequencyHz != frequencies[i] || band.GainDb != gains[i] || band.Q != 1 {
			t.Fatalf("band %d=%+v", i, band)
		}
	}
}

func TestContractEqualiserSimpleControlsFoldWithoutBands(t *testing.T) {
	// Expected values: js/ui/equalizer/eq-maths.ts legacyBandsFromSimpleControls, run with node
	// on zero bands, bass=3, mid=-1.5, treble=0.5.
	got := ContractEqualiser(LegacyEqualiser{Active: false, Bass: 3, Mid: -1.5, Treble: 0.5})
	want := []float64{3, 3, 1.5, -0.75, -1.5, -1.5, -0.75, 0.25, 0.5, 0.5}
	assertGains(t, got, want)
	if got.Enabled {
		t.Fatal("enabled must follow active")
	}
}

func TestContractEqualiserSimpleControlsAddToBands(t *testing.T) {
	// Expected values: legacyBandsFromSimpleControls([1..10], 2, 4, 6) under node.
	got := ContractEqualiser(LegacyEqualiser{Active: true, Bands: []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, Bass: 2, Mid: 4, Treble: 6})
	assertGains(t, got, []float64{3, 4, 4, 6, 9, 10, 9, 11, 15, 16})
	// Expected values: legacyBandsFromSimpleControls(bands, -1, 2.5, -0.5) under node.
	fractional := ContractEqualiser(LegacyEqualiser{Bands: []float64{1.25, -2, 0.5, 3, -4, 0, 2, 2, -1, 0.75}, Bass: -1, Mid: 2.5, Treble: -0.5})
	assertGains(t, fractional, []float64{0.25, -3, 0, 4.25, -1.5, 2.5, 3.25, 1.75, -1.5, 0.25})
}

func TestContractEqualiserAllZeroSimpleControlsIsNoOp(t *testing.T) {
	// legacyBandsFromSimpleControls with bass=mid=treble=0 returns the bands unchanged.
	got := ContractEqualiser(LegacyEqualiser{Bands: []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}})
	assertGains(t, got, []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
}

func assertGains(t *testing.T, got apitypes.Equaliser, want []float64) {
	t.Helper()
	if len(got.Bands) != len(want) {
		t.Fatalf("bands=%d want %d", len(got.Bands), len(want))
	}
	for i, band := range got.Bands {
		if band.GainDb != want[i] {
			t.Fatalf("band %d gain=%v want %v (all=%+v)", i, band.GainDb, want[i], got.Bands)
		}
	}
}

func TestContractEqualiserClampsPreampAndDropsNonFinite(t *testing.T) {
	got := ContractEqualiser(LegacyEqualiser{Active: true, Preamp: 99, Bands: []float64{math.NaN(), math.Inf(1), math.Inf(-1)}})
	if got.PreampDb != 24 {
		t.Fatalf("preamp=%v want 24", got.PreampDb)
	}
	if got.Bands[0].GainDb != 0 || got.Bands[1].GainDb != 0 || got.Bands[2].GainDb != 0 {
		t.Fatalf("bands=%+v", got.Bands)
	}
	if low := ContractEqualiser(LegacyEqualiser{Preamp: -99}); low.PreampDb != -24 {
		t.Fatalf("preamp=%v want -24", low.PreampDb)
	}
	if nan := ContractEqualiser(LegacyEqualiser{Preamp: math.NaN()}); nan.PreampDb != 0 {
		t.Fatalf("NaN preamp=%v want 0", nan.PreampDb)
	}
}

func TestPlanImportsLegacyEqualiserOnFirstBoot(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, dir, "settings.json", map[string]any{"equalizer": map[string]any{"active": true, "preamp": 4, "bass": 3, "mid": -1.5, "treble": 0.5}})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	eq := entity(t, r, storage.Settings)["playback"].(map[string]any)["equaliser"].(map[string]any)
	if eq["enabled"] != true || eq["preampDb"] != float64(4) {
		t.Fatalf("equaliser=%v", eq)
	}
	bands := eq["bands"].([]any)
	if len(bands) != 10 || bands[0].(map[string]any)["gainDb"] != float64(3) || bands[9].(map[string]any)["gainDb"] != float64(0.5) {
		t.Fatalf("bands=%v", bands)
	}
}

func TestPlanSkipsMalformedSimpleControl(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"equalizer":{"active":true,"bass":"loud"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	eq := entity(t, r, storage.Settings)["playback"].(map[string]any)["equaliser"].(map[string]any)
	if len(eq["bands"].([]any)) != 0 {
		t.Fatalf("malformed bass must skip the legacy equaliser: %v", eq)
	}
}

func TestPlanSkipsMalformedLegacyEqualiser(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"equalizer":{"active":"yes","bands":[1]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	eq := entity(t, r, storage.Settings)["playback"].(map[string]any)["equaliser"].(map[string]any)
	if len(eq["bands"].([]any)) != 0 {
		t.Fatalf("malformed legacy must leave bands empty: %v", eq)
	}
}
