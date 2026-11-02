package migration

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	err := filepath.WalkDir("testdata/legacy", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("testdata/legacy", path)
		if err != nil {
			return err
		}
		dest := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
func writeJSON(t *testing.T, dir, file string, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, file), b, 0600); err != nil {
		t.Fatal(err)
	}
}
func object(t *testing.T, value []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(value, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func entity(t *testing.T, r *Result, collection string) map[string]any {
	t.Helper()
	for _, e := range r.Entities {
		if e.Collection == collection {
			return object(t, e.Value)
		}
	}
	t.Fatalf("missing collection %s", collection)
	return nil
}
func loadSpec(t *testing.T) *openapi3.T {
	t.Helper()
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

// Locate the exact named schema through contract references, rather than matching
// an identically named property in an unrelated object.
func schemaValues(spec *openapi3.T, schema string, value any, wanted string) []map[string]any {
	var found []map[string]any
	var visit func(*openapi3.SchemaRef, any)
	visit = func(ref *openapi3.SchemaRef, v any) {
		if ref == nil || ref.Value == nil {
			return
		}
		if ref.Ref == "#/components/schemas/"+wanted {
			if m, ok := v.(map[string]any); ok {
				found = append(found, m)
			}
		}
		s := ref.Value
		if m, ok := v.(map[string]any); ok {
			for k, prop := range s.Properties {
				if child, ok := m[k]; ok {
					visit(prop, child)
				}
			}
		}
		if arr, ok := v.([]any); ok {
			for _, child := range arr {
				visit(s.Items, child)
			}
		}
		for _, variant := range s.OneOf {
			if variant.Value.VisitJSON(v) == nil {
				visit(variant, v)
			}
		}
		for _, variant := range s.AllOf {
			visit(variant, v)
		}
	}
	root := spec.Components.Schemas[schema]
	if schema == wanted {
		if m, ok := value.(map[string]any); ok {
			found = append(found, m)
		}
	}
	visit(root, value)
	return found
}
func TestMigrationAllFields(t *testing.T) {
	r, err := Plan(ctx, fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	var manifest []struct{ Field, Schema, Pointer string }
	b, err := os.ReadFile("../../api/fixtures/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	spec := loadSpec(t)
	cases := 0
	for _, f := range manifest {
		if f.Field == "" {
			continue
		}
		cases++
		t.Run(f.Field, func(t *testing.T) {
			prop := f.Pointer[strings.LastIndex(f.Pointer, "/")+1:]
			var values []map[string]any
			for _, e := range r.Entities {
				values = append(values, schemaValues(spec, schemaFor(e.Collection), object(t, e.Value), f.Schema)...)
			}
			for _, a := range r.Appends {
				values = append(values, schemaValues(spec, "PlayHistoryEntry", object(t, a.Value), f.Schema)...)
			}
			for _, receipt := range r.Receipts {
				values = append(values, schemaValues(spec, "ObservationReceipt", object(t, receipt.Response), f.Schema)...)
			}
			credentials := apitypes.CredentialStore{DeviceAuthTokens: map[string]apitypes.CredentialRecord{}}
			for _, e := range r.Entities {
				if e.Collection == storage.Credentials {
					var credential apitypes.CredentialRecord
					if err := json.Unmarshal(e.Value, &credential); err != nil {
						t.Fatal(err)
					}
					credentials.DeviceAuthTokens[e.ID] = credential
				}
			}
			values = append(values, schemaValues(spec, "CredentialStore", object(t, mustJSON(t, credentials)), f.Schema)...)
			// Removed fields are independently attributed to their ledger number.
			if f.Schema == "MigrationIssue" {
				for _, issue := range r.Issues {
					if issue.Field == f.Field && issue.Kind == "removed" && issue.Resolution != "" {
						return
					}
				}
				t.Fatalf("missing removed-field resolution: %s", f.Field)
			}
			for _, v := range values {
				if _, ok := v[prop]; ok {
					return
				}
			}
			t.Fatalf("no stored %s.%s", f.Schema, prop)
		})
	}
	if cases != 59 {
		t.Fatalf("ledger cases = %d", cases)
	}
	track := entity(t, r, storage.Tracks)
	metadata := track["metadata"].(map[string]any)
	if metadata["artistText"] != "Artist / Band" || !reflect.DeepEqual(metadata["genres"], []any{"Rock; Pop"}) {
		t.Fatalf("text was split: %v", metadata)
	}
	technical := metadata["originalTechnicalMetadata"].(map[string]any)
	if technical["byteSize"] != "9007199254740993" {
		t.Fatal(technical)
	}
	if track["availability"].(map[string]any)["localAudio"] != false {
		t.Fatal("trusted legacy availability")
	}
	if strings.Contains(string(mustJSON(t, r.Entities)), "legacy-secret-token") {
		t.Fatal("plaintext token in entity")
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func TestCodeOnlySettingsMigration(t *testing.T) {
	t.Run("A05", TestDevicePreferenceCutover)
	dir := fixture(t)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	settings := entity(t, r, storage.Settings)
	cache := settings["cache"].(map[string]any)
	p := settings["playback"].(map[string]any)
	if cache["minimumFreeBytes"] != "1342177280" || cache["preferredProfile"] != "mp3_320" || p["defaultVolume"] != float64(1) {
		t.Fatal(settings)
	}
	if p["selectionPolicy"] != "analysed" || settings["library"].(map[string]any)["importPolicy"] != "copy" {
		t.Fatal(settings)
	}
	if entity(t, r, storage.LocalIdentity)["deviceId"] != "dev_local" {
		t.Fatal("identity changed")
	}
	if entity(t, r, storage.UiPreferences)["visualiserMode"] != "static" {
		t.Fatal("UI preference lost")
	}
	if cache["evictionPolicy"] != "lru" || entity(t, r, storage.LibraryRoots)["available"] != false {
		t.Fatal("cache policy or missing library root lost")
	}
	if len(entitiesIn(r, storage.CollectionPreferences)) != 2 || len(entitiesIn(r, storage.PlaylistEntries)) != 2 {
		t.Fatal("collection roots or duplicate playlist occurrences lost")
	}
	mapped, err := (Migrator{OutputIDs: map[string]string{"output-1": "native-output-1"}}).Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	outputs := entity(t, mapped, storage.Settings)["platform"].(map[string]any)["hiddenOutputIds"]
	if !reflect.DeepEqual(outputs, []any{"native-output-1"}) {
		t.Fatal("verified output mapping not applied")
	}
	for input, want := range map[string]string{"loop-one": "one", "loop-all": "all", "normal": "off", "future": "off"} {
		t.Run(input, func(t *testing.T) {
			d := fixture(t)
			writeJSON(t, d, "settings.json", map[string]any{"playbackMode": input, "cdRipMode": "unknown"})
			result, err := Plan(ctx, d)
			if err != nil {
				t.Fatal(err)
			}
			if got := entity(t, result, storage.Settings)["playback"].(map[string]any)["defaultRepeat"]; got != want {
				t.Fatalf("%v != %s", got, want)
			}
			if len(result.Issues) == 0 {
				t.Fatal("unknown setting silently defaulted")
			}
		})
	}
}
func TestMigrationStoredSchemas(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	r, err := Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spec := loadSpec(t)
	for _, e := range r.Entities {
		name := schemaFor(e.Collection)
		if name == "" {
			t.Fatalf("missing schema: %s", e.Collection)
		}
		if err := spec.Components.Schemas[name].Value.VisitJSON(object(t, e.Value)); err != nil {
			t.Errorf("%s/%s: %v", e.Collection, e.ID, err)
		}
	}
	for _, a := range r.Appends {
		if err := spec.Components.Schemas["PlayHistoryEntry"].Value.VisitJSON(object(t, a.Value)); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range r.Receipts {
		if err := spec.Components.Schemas["ObservationReceipt"].Value.VisitJSON(object(t, a.Response)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"library.json", "settings.json", "Playlists/My list.m3u8", "Artworks/cover.png"} {
		src, _ := os.ReadFile(filepath.Join(dir, name))
		path := filepath.Join(r.BackupRef, name)
		dest, err := os.ReadFile(path)
		if err != nil || string(src) != string(dest) {
			t.Fatalf("backup %s: %v", name, err)
		}
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0400 {
			t.Fatal(info.Mode())
		}
	}
}
func TestMigrationIdempotency(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	commits := 0
	repo.Subscribe(func(repository.CommitResult) { commits++ })
	first, err := Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, err := Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if commits != 1 || first.Revision != second.Revision || !second.AlreadyApplied {
		t.Fatalf("commits=%d, first=%+v, second=%+v", commits, first, second)
	}
	if len(second.Entities) != 0 || len(second.Appends) != 0 || len(second.Receipts) != 0 {
		t.Fatal("re-run replayed entity or history copies")
	}
	if !reflect.DeepEqual(first.Migration.Summary, second.Migration.Summary) || !reflect.DeepEqual(first.IDMappings, second.IDMappings) {
		t.Fatal("re-run lost summary or mappings")
	}
	stat := entity(t, first, storage.TrackStatistics)
	if stat["playCount"] != "5" {
		t.Fatal(stat)
	}
	writeJSON(t, dir, "analysed-queue.json", map[string]any{})
	if _, err := Apply(ctx, repo, dir, t.TempDir()); err == nil {
		t.Fatal("changed digest accepted")
	}
	if commits != 1 {
		t.Fatal("changed input committed")
	}
}
func TestMigrationRootsAtomicity(t *testing.T) {
	points := []repository.CrashPoint{repository.BeforeTransaction, repository.AfterEntities, repository.AfterChangeLog, repository.AfterReceipts, repository.AfterOutbox, repository.AfterJobs, repository.AfterAppends, repository.BeforeCommit, repository.AfterCommit}
	for _, point := range points {
		t.Run(string(point), func(t *testing.T) {
			dir := fixture(t)
			now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
			m := Migrator{Now: func() time.Time { return now }}
			expected, err := m.Plan(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			db := t.TempDir()
			hit := false
			repo, err := repository.Open(db, repository.Options{CrashHook: func(p repository.CrashPoint) error {
				if p == point {
					hit = true
					return errors.New("simulated crash")
				}
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Apply(ctx, repo, dir, t.TempDir())
			if err == nil || !hit {
				t.Fatalf("crash hook not exercised: %v", err)
			}
			repo.Close()
			repo, err = repository.Open(db, repository.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			snap, err := repo.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			markers, _ := snap.List(storage.Migrations, repository.ListOptions{})
			tracks, _ := snap.List(storage.Tracks, repository.ListOptions{})
			mappings, _ := snap.List(storage.MigrationIDMappings, repository.ListOptions{Limit: 10000})
			if point == repository.AfterCommit {
				if len(mappings) != len(expected.IDMappings) {
					t.Fatal("mapping rows partially committed")
				}
			} else if len(mappings) != 0 {
				t.Fatal("mapping rows survived failed transaction")
			}
			history, _ := snap.ScanStream(storage.HistoryStream, "", 100)
			_, receipt := snap.Receipt("migration:observation:event-1")
			rev := snap.Revision()
			for _, e := range expected.Entities {
				value, exists := snap.Get(e.Collection, e.ID)
				if exists != (point == repository.AfterCommit) {
					t.Fatalf("atomicity failed for %s/%s", e.Collection, e.ID)
				}
				if exists && e.Collection != storage.Migrations {
					got, want := object(t, value), object(t, e.Value)
					if e.Collection == storage.Credentials {
						if strings.HasPrefix(got["secretRef"].(string), "pending:") {
							t.Fatal("unresolved secret reference committed")
						}
						delete(got, "secretRef")
						delete(want, "secretRef")
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("partially stored entity %s/%s", e.Collection, e.ID)
					}
				}
			}
			for _, want := range expected.Receipts {
				if got, exists := snap.Receipt(want.Key); exists != (point == repository.AfterCommit) || (exists && !reflect.DeepEqual(got.Response, want.Response)) {
					t.Fatalf("receipt atomicity failed: %s", want.Key)
				}
			}
			if point == repository.AfterCommit && len(history) != len(expected.Appends) {
				t.Fatal("history partially appended")
			}
			if err = snap.Err(); err != nil {
				t.Fatal(err)
			}
			snap.Close()
			if point == repository.AfterCommit {
				if len(markers) != 1 || len(tracks) != 3 || len(history) == 0 || !receipt || rev != "1" {
					t.Fatalf("partial committed migration: %d %d %d %v %s", len(markers), len(tracks), len(history), receipt, rev)
				}
			} else if len(markers) != 0 || len(tracks) != 0 || len(history) != 0 || receipt || rev != "0" {
				t.Fatal("partial migration")
			}
			if _, err := Apply(ctx, repo, dir, t.TempDir()); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"library", "settings", "playcounts", "playcounts-base", "playcounts-base-migration", "sync-play-events", "sync-remote-catalog", "collection-shuffle"} {
		t.Run("invalid-"+name, func(t *testing.T) {
			dir := fixture(t)
			if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Plan(ctx, dir); err == nil {
				t.Fatal("corrupt root ignored")
			}
		})
	}
}

func TestMigrationAmendedStorage(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	r, err := Apply(ctx, repo, fixture(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	raw, ok := snap.Get(storage.Migrations, r.Migration.MigrationId)
	if !ok {
		t.Fatal("missing marker")
	}
	marker := object(t, raw)
	if _, ok := marker["entities"]; ok {
		t.Error("marker contains entity copies")
	}
	var stored apitypes.MigrationCommit
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Summary.EntityCounts) == 0 || stored.Summary.HistoryAppends != len(r.Appends) || stored.Summary.Issues != len(r.Issues) || stored.AppliedRevision != r.Revision || stored.BackupRef != r.BackupRef {
		t.Errorf("incomplete summary: %+v", stored)
	}
	counts := map[string]int{}
	for _, e := range r.Entities {
		counts[e.Collection]++
		saved, ok := snap.Get(e.Collection, e.ID)
		if !ok || string(saved) != string(e.Value) {
			t.Fatalf("entity missing from commit: %s/%s", e.Collection, e.ID)
		}
	}
	if !reflect.DeepEqual(counts, stored.Summary.EntityCounts) {
		t.Errorf("counts: %v != %v", counts, stored.Summary.EntityCounts)
	}
	rows, next := snap.List(storage.MigrationIDMappings, repository.ListOptions{Limit: 10000})
	if next != "" || len(rows) != len(r.IDMappings) {
		t.Fatalf("mapping rows=%d want=%d", len(rows), len(r.IDMappings))
	}
	for _, row := range rows {
		var mapping apitypes.MigrationIdMapping
		if err := json.Unmarshal(row.Value, &mapping); err != nil {
			t.Fatal(err)
		}
		if mapping.MigrationId != r.Migration.MigrationId || r.IDMappings[mapping.Kind+":"+mapping.LegacyKey] != mapping.NewId {
			t.Fatal(mapping)
		}
	}
	for _, e := range entitiesIn(r, storage.Devices) {
		device := object(t, e.Value)
		if _, ok := device["legacyAddress"]; ok {
			t.Fatal("public device contains private address")
		}
		if _, ok := device["needsPairing"]; ok {
			t.Fatal("public device contains migration state")
		}
		raw, ok := snap.Get(storage.LegacyDevices, e.ID)
		if !ok || object(t, raw)["needsPairing"] != true {
			t.Fatal("missing legacy device")
		}
	}
	if entity(t, r, storage.LegacyDevices)["legacyAddress"] == nil {
		t.Fatal("legacy address lost")
	}
	if snap.Err() != nil {
		t.Fatal(snap.Err())
	}
}

func TestSelectionScoreWithoutTimestamp(t *testing.T) {
	dir := fixture(t)
	writeJSON(t, dir, "analysed-queue.json", map[string]any{"track-local": map[string]any{"score": 1.25}})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	stat := entity(t, r, storage.SelectionStatistics)
	if stat["score"] != 1.25 {
		t.Fatal(stat)
	}
	if _, ok := stat["lastSkippedAt"]; ok {
		t.Fatal("timestamp invented")
	}
}
