package migration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func entitiesIn(r *Result, collection string) []repository.EntityChange {
	var out []repository.EntityChange
	for _, e := range r.Entities {
		if e.Collection == collection {
			out = append(out, e)
		}
	}
	return out
}
func readFixtureJSON(t *testing.T, dir, file string) any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err = dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMigrationCountPolicies(t *testing.T) {
	for _, tc := range []struct {
		name                string
		count               int
		marker              bool
		base                int
		wantBase, wantTotal string
		underflow           bool
	}{
		{"ordinary", 5, false, 0, "4", "5", false}, {"underflow", 0, false, 0, "0", "1", true}, {"existing-base", 100, true, 4, "4", "5", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			writeJSON(t, dir, "playcounts.json", map[string]any{"missing/song.flac": map[string]any{"count": tc.count, "history": []string{"2024-01-02T03:04:05Z", "2024-01-03T03:04:05Z", "2024-01-03T03:04:05Z"}}})
			writeJSON(t, dir, "playcounts-base-migration.json", map[string]bool{"migrated": tc.marker})
			writeJSON(t, dir, "playcounts-base.json", map[string]any{"missing/song.flac": map[string]any{"count": tc.base, "history": []string{}}})
			r, err := Plan(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			if got := entity(t, r, storage.LegacyCountBases)["count"]; got != tc.wantBase {
				t.Fatalf("base=%v", got)
			}
			if got := entity(t, r, storage.TrackStatistics)["playCount"]; got != tc.wantTotal {
				t.Fatalf("count=%v", got)
			}
			underflow := false
			for _, i := range r.Issues {
				underflow = underflow || i.Kind == "countUnderflow"
			}
			if underflow != tc.underflow {
				t.Fatal("underflow issue mismatch")
			}
			if !tc.marker {
				covered := 0
				for _, a := range r.Appends {
					if entry := object(t, a.Value); entry["countContribution"] == "baseCovered" && entry["observation"].(map[string]any)["trackId"] == "track-local" {
						covered++
					}
				}
				if covered != 2 {
					t.Fatalf("same-time occurrences lost: %d", covered)
				}
			}
		})
	}
}
func TestMigrationEventResolutionAndQuarantine(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mutate       func([]any) []any
		observations int
		total        string
		unresolved   int
	}{
		{"exact-duplicate", func(events []any) []any { return append(events, events[0]) }, 1, "5", 0},
		{"conflicting-id", func(events []any) []any {
			other := map[string]any{}
			for k, v := range events[0].(map[string]any) {
				other[k] = v
			}
			other["durationPlayedMs"] = 30002
			return append(events, other)
		}, 0, "5", 2},
		{"conflicting-sequence", func(events []any) []any {
			other := map[string]any{}
			for k, v := range events[0].(map[string]any) {
				other[k] = v
			}
			other["eventId"] = "other"
			return append(events, other)
		}, 0, "5", 2},
		{"unresolved", func(events []any) []any { events[0].(map[string]any)["trackId"] = "missing"; return events }, 0, "5", 1},
		{"bad-time", func(events []any) []any { events[0].(map[string]any)["playedAt"] = "yesterday"; return events }, 0, "5", 1},
		{"unsafe-duration", func(events []any) []any {
			events[0].(map[string]any)["durationPlayedMs"] = 9007199254740992
			return events
		}, 0, "5", 1},
		{"unknown-finish", func(events []any) []any { events[0].(map[string]any)["completed"] = false; return events }, 1, "5", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			events := readFixtureJSON(t, dir, "sync-play-events.json").([]any)
			writeJSON(t, dir, "sync-play-events.json", tc.mutate(events))
			r, err := Plan(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entitiesIn(r, "observations")) != tc.observations || len(entitiesIn(r, storage.UnresolvedHistory)) != tc.unresolved {
				t.Fatalf("observations=%d unresolved=%d", len(entitiesIn(r, "observations")), len(entitiesIn(r, storage.UnresolvedHistory)))
			}
			if entity(t, r, storage.TrackStatistics)["playCount"] != tc.total {
				t.Fatal("count changed")
			}
			if tc.name == "unknown-finish" && entity(t, r, "observations")["finishReason"] != "unknown" {
				t.Fatal("false became userSkip")
			}
		})
	}
}
func TestMigrationUnknownTrackType(t *testing.T) {
	dir := fixture(t)
	songs := readFixtureJSON(t, dir, "library.json").([]any)
	songs[0].(map[string]any)["type"] = "future"
	writeJSON(t, dir, "library.json", songs)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, track := range entitiesIn(r, storage.Tracks) {
		if object(t, track.Value)["id"] == "track-local" {
			t.Fatal("unknown source coerced to file")
		}
	}
}
func TestMigrationNestedArtwork(t *testing.T) {
	dir := fixture(t)
	if err := os.Mkdir(filepath.Join(dir, "Artworks", "thumbnails"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "Artworks", "thumb.png"), filepath.Join(dir, "Artworks", "thumbnails", "thumb.png")); err != nil {
		t.Fatal(err)
	}
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	association := entity(t, r, "artworkAssociations")
	if len(association["renditions"].([]any)) != 2 {
		t.Fatal("scanner thumbnail directory ignored")
	}
}
func TestMigrationPlanIncludesMarker(t *testing.T) {
	dir := fixture(t)
	before, err := readInputs(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entitiesIn(r, storage.Migrations)) != 1 {
		t.Fatal("dry run omitted migration marker")
	}
	after, err := readInputs(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("dry run changed source")
	}
}

type memorySecrets struct {
	values map[repository.SecretRef][]byte
	next   int
}

func (s *memorySecrets) Put(_ context.Context, b []byte) (repository.SecretRef, error) {
	s.next++
	ref := repository.SecretRef(time.Unix(int64(s.next), 0).Format(time.RFC3339))
	if s.values == nil {
		s.values = map[repository.SecretRef][]byte{}
	}
	s.values[ref] = append([]byte(nil), b...)
	return ref, nil
}
func (s *memorySecrets) Get(_ context.Context, ref repository.SecretRef) ([]byte, error) {
	return s.values[ref], nil
}
func (s *memorySecrets) Delete(_ context.Context, ref repository.SecretRef) error {
	delete(s.values, ref)
	return nil
}

type conflictRepository struct {
	repository.Repository
	request repository.CommitRequest
}

func (r *conflictRepository) Commit(ctx context.Context, request repository.CommitRequest) (repository.CommitResult, error) {
	r.request = request
	_, err := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: request.ExpectedRevision})
	if err != nil {
		return repository.CommitResult{}, err
	}
	return r.Repository.Commit(ctx, request)
}
func TestMigrationConflictCleansSecrets(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	port := &conflictRepository{Repository: repo}
	secrets := &memorySecrets{}
	_, err = (Migrator{Secrets: secrets}).Apply(ctx, port, fixture(t), t.TempDir())
	if !errors.Is(err, repository.ErrRevisionConflict) {
		t.Fatalf("expected conflict: %v", err)
	}
	if len(secrets.values) != 0 {
		t.Fatal("unreferenced secret leaked on conflict")
	}
	if port.request.ExpectedRevision != "0" {
		t.Fatal("revision not fixed before planning")
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	markers, _ := snapshot.List(storage.Migrations, repository.ListOptions{})
	if len(markers) != 0 {
		t.Fatal("conflicting migration committed")
	}
}
func TestDevicePreferenceCutover(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	input := apitypes.LegacyDevicePreferenceImport{MigrationId: "native-v1", TargetDeviceId: "dev_phone", DefaultRepeat: "one", DefaultShuffle: true}
	first, err := ImportDevicePreferences(ctx, repo, input)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ImportDevicePreferences(ctx, repo, input)
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != again.Revision {
		t.Fatal("native preferences counted twice")
	}
	input.DefaultRepeat = "all"
	input.MigrationId = "different"
	last, err := ImportDevicePreferences(ctx, repo, input)
	if err != nil {
		t.Fatal(err)
	}
	if last.Defaults.DefaultRepeat != "one" || last.Revision != first.Revision {
		t.Fatal("existing Go defaults lost priority")
	}
}

func TestMigrationWebPArtwork(t *testing.T) {
	dir := fixture(t)
	// Synthetic 1x1 VP8 WebP, matching the scanner's persisted container format.
	data, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "Artworks", "cover.webp"), data, 0600); err != nil {
		t.Fatal(err)
	}
	songs := readFixtureJSON(t, dir, "library.json").([]any)
	songs[0].(map[string]any)["artwork"] = map[string]string{"full": "cover.webp"}
	writeJSON(t, dir, "library.json", songs)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entitiesIn(r, storage.ArtworkAssociations)) != 1 {
		t.Fatal("scanner WebP artwork rejected")
	}
}
func TestMigrationPlanDeterministic(t *testing.T) {
	dir := fixture(t)
	now := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	m := Migrator{Now: func() time.Time { return now }}
	first, err := m.Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		next, err := m.Plan(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first.Entities, next.Entities) {
			t.Fatal("same files produced different prospective entities")
		}
	}
}

func TestMigrationCredentialsAndLegacyMirror(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	// The old store adapter may already have mirrored inputs at a nonzero revision.
	if _, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.Legacy, ID: "library", Value: []byte("[]")}}}); err != nil {
		t.Fatal(err)
	}
	secrets := &memorySecrets{}
	r, err := (Migrator{Secrets: secrets}).Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.Revision != "2" || len(secrets.values) != 1 {
		t.Fatal("legacy mirror revision or secret count incorrect")
	}
	for _, e := range r.Entities {
		for _, secret := range []string{"legacy-secret-token", "outbound-peer-token"} {
			if bytes.Contains(e.Value, []byte(secret)) {
				t.Fatalf("plaintext credential in %s", e.Collection)
			}
		}
	}
	record := entity(t, r, storage.Credentials)
	if record["revokedAt"] == nil || len(record["scopes"].([]any)) != 0 {
		t.Fatal("legacy token still authorised")
	}
	secret, err := secrets.Get(ctx, repository.SecretRef(record["secretRef"].(string)))
	if err != nil || !bytes.Contains(secret, []byte("legacy-secret-token")) {
		t.Fatal("token did not reach SecretStore")
	}
	again, err := (Migrator{Secrets: secrets}).Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if again.Revision != r.Revision || secrets.next != 1 {
		t.Fatal("re-run wrote another secret")
	}
}
func TestMigrationReadFailuresAndBackupFailure(t *testing.T) {
	for _, name := range []string{"library.json", "settings.json", "playcounts.json", "playcounts-base.json", "playcounts-base-migration.json", "sync-play-events.json", "sync-remote-catalog.json", "collection-shuffle.json"} {
		t.Run(name, func(t *testing.T) {
			dir := fixture(t)
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := Plan(ctx, dir); err == nil {
				t.Fatal("unreadable root ignored")
			}
		})
	}
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	backup := filepath.Join(t.TempDir(), "file")
	if err = os.WriteFile(backup, []byte("not a directory"), 0400); err != nil {
		t.Fatal(err)
	}
	if _, err = Apply(ctx, repo, dir, backup); err == nil {
		t.Fatal("backup failure ignored")
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if snapshot.Revision() != "0" {
		t.Fatal("committed before backup")
	}
}
func TestMigrationPlaylistRenameReferences(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	first, err := Apply(ctx, repo, fixture(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	playlist := entitiesIn(first, storage.Playlists)[0]
	var value apitypes.Playlist
	if err = json.Unmarshal(playlist.Value, &value); err != nil {
		t.Fatal(err)
	}
	value.Title = "Renamed"
	if _, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: first.Revision, Entities: []repository.EntityChange{{Collection: storage.Playlists, ID: playlist.ID, Value: encode(value)}}}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	for _, entry := range entitiesIn(first, storage.PlaylistEntries) {
		if parent := first.IDMappings["playlistEntryParent:"+entry.ID]; parent != playlist.ID {
			t.Fatal("entry keyed by mutable playlist title")
		}
	}
	pref, ok := snapshot.Get(storage.CollectionPreferences, playlist.ID)
	if !ok || object(t, pref)["collectionId"] != playlist.ID {
		t.Fatal("shuffle preference lost on rename")
	}
}

func TestMigrationPreservesOriginalNumbersAndUnknownValues(t *testing.T) {
	dir := fixture(t)
	songs := readFixtureJSON(t, dir, "library.json").([]any)
	song := songs[0].(map[string]any)
	song["duration"] = json.Number("123.123456789")
	song["genre"] = 42
	writeJSON(t, dir, "library.json", songs)
	analysed := readFixtureJSON(t, dir, "analysed-queue.json").(map[string]any)
	analysed["track-local"].(map[string]any)["score"] = json.Number("1.123456789")
	writeJSON(t, dir, "analysed-queue.json", analysed)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if entity(t, r, storage.Tracks)["durationSeconds"] != 123.123456789 || entity(t, r, storage.SelectionStatistics)["score"] != 1.123456789 {
		t.Fatal("legacy numbers rounded to float32")
	}
	found := false
	for _, issue := range r.Issues {
		if issue.Field == "F13" && issue.Kind == "invalid" {
			found = true
		}
	}
	if !found {
		t.Fatal("unknown genre silently defaulted")
	}
}

func TestDevicePreferenceExistingGoDefaults(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	existing := apitypes.LegacyDevicePreferenceImport{MigrationId: "go", TargetDeviceId: "dev_phone", DefaultRepeat: "all"}
	if _, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.DevicePlaybackDefaults, ID: "dev_phone", Value: encode(existing)}}}); err != nil {
		t.Fatal(err)
	}
	input := apitypes.LegacyDevicePreferenceImport{MigrationId: "native-v1", TargetDeviceId: "dev_phone", DefaultRepeat: "one", DefaultShuffle: true}
	first, err := ImportDevicePreferences(ctx, repo, input)
	if err != nil {
		t.Fatal(err)
	}
	if first.Defaults.DefaultRepeat != "all" {
		t.Fatal("Go defaults overwritten")
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if _, ok := snapshot.Receipt("migration:devicePreferences:dev_phone"); !ok {
		t.Fatal("no receipt when Go defaults took priority")
	}
	again, err := ImportDevicePreferences(ctx, repo, input)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, again) {
		t.Fatal("receipt changed on re-run")
	}
}
func TestMigrationNoOpAfterLaterChanges(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	first, err := Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: first.Revision, Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: "track-local", Delete: true}}}); err != nil {
		t.Fatal(err)
	}
	again, err := Apply(ctx, repo, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Migration.Summary, again.Migration.Summary) || !reflect.DeepEqual(first.IDMappings, again.IDMappings) || len(again.Entities) != 0 || again.Revision != first.Revision {
		t.Fatal("no-op did not return original migration summary")
	}
	snapshot, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if _, ok := snapshot.Get(storage.Tracks, "track-local"); ok {
		t.Fatal("no-op resurrected deleted track")
	}
	if snapshot.Revision() != "2" {
		t.Fatal("no-op advanced repository revision")
	}
}

func TestMigrationBackupInsideLegacyDirectory(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	first, err := Apply(ctx, repo, dir, filepath.Join(dir, "migration-backups"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Apply(ctx, repo, dir, filepath.Join(dir, "migration-backups"))
	if err != nil {
		t.Fatal(err)
	}
	if !again.AlreadyApplied || first.Migration.InputDigest != again.Migration.InputDigest {
		t.Fatal("backup changed input digest")
	}
}
func TestMigrationMarkerRequiresBaseRoot(t *testing.T) {
	dir := fixture(t)
	writeJSON(t, dir, "playcounts-base-migration.json", map[string]bool{"migrated": true})
	if err := os.Remove(filepath.Join(dir, "playcounts-base.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Plan(ctx, dir); err == nil {
		t.Fatal("migrated marker silently erased missing count base")
	}
}

func TestMigrationRepairsMissingTrackReferences(t *testing.T) {
	dir := fixture(t)
	songs := readFixtureJSON(t, dir, "library.json").([]any)
	songs[0].(map[string]any)["id"] = ""
	writeJSON(t, dir, "library.json", songs)
	events := readFixtureJSON(t, dir, "sync-play-events.json").([]any)
	events[0].(map[string]any)["trackId"] = "missing/song.flac"
	delete(events[0].(map[string]any), "matchKey")
	writeJSON(t, dir, "sync-play-events.json", events)
	result, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	repaired := result.IDMappings["track:library:0"]
	if repaired == "" || len(entitiesIn(result, storage.Observations)) != 1 {
		t.Fatal("missing track ID reference not repaired")
	}
	if entity(t, result, storage.Observations)["trackId"] != repaired {
		t.Fatal("observation linked to wrong track")
	}
}
