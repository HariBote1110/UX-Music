package contracttest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func TestPhase3RuntimeComposition(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			page := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
			if len(page.Items) != 0 {
				t.Fatal("expected empty catalogue")
			}
			invoke[api.PlaylistPage](t, e, "listPlaylists", map[string]any{})
			if allows(t, tr, "getCache") {
				invoke[api.CacheState](t, e, "getCache", map[string]any{})
			}
		})
	}
}

func changeSequence(t *testing.T, repo repository.Repository) string {
	t.Helper()
	s, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sequence := "0"
	for {
		entries, next := s.ChangeLog(sequence, 200)
		for _, v := range entries {
			sequence = v.Sequence
		}
		if next == "" {
			break
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return sequence
}

func cursorWatermark(t *testing.T, cursor string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(cursor, ".")[0])
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Sequence string `json:"sequence"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v.Sequence
}

func TestPhase3PrivateEventsAndWatermark(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			// Every stored collection outside the public allowlist must remain quiet.
			public := map[string]bool{storage.Tracks: true, storage.Albums: true, storage.Artists: true, storage.Playlists: true, storage.PlaylistEntries: true, storage.Lyrics: true, storage.TrackStatistics: true, storage.ArtworkAssociations: true, storage.ArtworkDescriptors: true, storage.RemoteArtworkAvailability: true, storage.LibraryRoots: true, storage.CollectionPreferences: true, storage.Settings: true, storage.Devices: true, storage.PairingInvites: true, storage.Assets: true}
			observer := e
			if tr == lan {
				observer = newEndpoint(t, f, ipc)
			}
			closeStream := observer.subscribe(t, []string{"library", "availability", "local.settings", "local.network", "jobs", "playback", "queue"})
			defer closeStream()
			for collection := range storage.Schemas {
				if public[collection] {
					continue
				}
				// The event projector must never interpret private record bytes.
				_, err := f.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: collection, ID: "private", Value: []byte(`{"secret":"private-sentinel"}`)}}, ChangeLog: []repository.ChangeLogEntry{{Collection: collection, ID: "private", Value: []byte(`{"secret":"private-sentinel"}`)}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.repo.Commit(context.Background(), repository.CommitRequest{Receipts: []repository.Receipt{{Key: "private_receipt", Response: []byte(`{"secret":"private-sentinel"}`)}}}); err != nil {
				t.Fatal(err)
			}
			observer.events(t, 0)
			got := invoke[api.EventBatch](t, e, "readEventBatch", map[string]any{"query": map[string]any{"topics": []string{"library"}}})
			want := changeSequence(t, f.repo)
			if got.EventWatermark != want || cursorWatermark(t, got.SnapshotCursor) != want {
				t.Fatalf("watermark=%s cursor=%s ChangeLog=%s", got.EventWatermark, cursorWatermark(t, got.SnapshotCursor), want)
			}
		})
	}
}

func TestPhase3PublicEvents(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			observer := e
			topics := []string{"library", "availability"}
			if tr == lan {
				observer = newEndpoint(t, f, ipc)
			}
			topics = append(topics, "local.settings", "local.network")
			observer.subscribe(t, topics)
			public := map[string]string{storage.Tracks: "library.changed", storage.Albums: "library.changed", storage.Artists: "library.changed", storage.Playlists: "library.playlistChanged", storage.PlaylistEntries: "library.playlistChanged", storage.Lyrics: "library.changed", storage.TrackStatistics: "library.changed", storage.ArtworkAssociations: "library.changed", storage.ArtworkDescriptors: "library.changed", storage.RemoteArtworkAvailability: "library.changed", storage.LibraryRoots: "library.changed", storage.CollectionPreferences: "library.changed", storage.Settings: "local.settings.changed", storage.Devices: "local.network.changed", storage.PairingInvites: "local.network.changed", storage.Assets: "library.changed"}
			for collection, kind := range public {
				_, err := f.repo.Commit(context.Background(), repository.CommitRequest{ChangeLog: []repository.ChangeLogEntry{{Collection: collection, ID: "public_test", Value: []byte(`{}`)}}})
				if err != nil {
					t.Fatal(err)
				}
				select {
				case raw := <-observer.frames:
					validateHTTPResponse(t, "subscribeEvents", 200, raw)
					v := decodeDTO[api.EventEnvelope](t, raw)
					if v.Kind != kind || v.Sequence != changeSequence(t, f.repo) {
						t.Fatalf("collection=%s kind=%s sequence=%s", collection, v.Kind, v.Sequence)
					}
				case <-timeAfter():
					t.Fatalf("no event for %s", collection)
				}
			}
			observer.events(t, 0)
		})
	}
}
func TestPhase3WatermarkRestart(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			dir := t.TempDir()
			f := newFixture(t, server.APIRuntimeOptions{DataDir: dir})
			e := newEndpoint(t, f, tr)
			_, err := f.repo.Commit(context.Background(), repository.CommitRequest{ChangeLog: []repository.ChangeLogEntry{{Collection: storage.PairingSecrets, ID: "private", Value: []byte(`{}`)}, {Collection: storage.Tracks, ID: "public", Value: []byte(`{}`)}}})
			if err != nil {
				t.Fatal(err)
			}
			want := changeSequence(t, f.repo)
			before := invoke[api.EventBatch](t, e, "readEventBatch", map[string]any{"query": map[string]any{"topics": []string{"library"}}})
			if before.EventWatermark != want {
				t.Fatal("initial watermark differs")
			}
			f.close()
			again := newFixture(t, server.APIRuntimeOptions{DataDir: dir})
			after := invoke[api.EventBatch](t, newEndpoint(t, again, tr), "readEventBatch", map[string]any{"query": map[string]any{"topics": []string{"library"}}})
			if after.EventWatermark != want || cursorWatermark(t, after.SnapshotCursor) != want {
				t.Fatal("watermark changed across restart")
			}
		})
	}
}

func TestPhase3AssetEvents(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			put(t, f, entity(t, storage.Tracks, "track_public", map[string]any{"id": "track_public", "source": map[string]any{"kind": "file", "assetId": "asset_public"}}))
			e.subscribe(t, []string{"availability"})
			_, err := f.repo.Commit(context.Background(), repository.CommitRequest{ChangeLog: []repository.ChangeLogEntry{{Collection: storage.Assets, ID: "asset_public", Value: []byte(`{}`)}}})
			if err != nil {
				t.Fatal(err)
			}
			events := e.events(t, 1)
			v := decodeDTO[struct {
				Payload api.EventPayload `json:"payload"`
			}](t, events[0])
			payload, err := v.Payload.AsAvailabilityChanged()
			if err != nil {
				t.Fatal(err)
			}
			if payload.TrackId != "track_public" {
				t.Fatalf("availability trackId=%s", payload.TrackId)
			}
		})
	}
}
