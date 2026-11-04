package contracttest

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/server"
)

type phase3Scanner struct{ path string }

func (s phase3Scanner) Scan(context.Context, []string) ([]scanner.Song, error) {
	return []scanner.Song{{Path: s.path, Title: "Scanned", Album: "Album", Artist: "Artist", FileType: ".flac"}}, nil
}

type phase3Dialog struct {
	paths []string
	err   error
}

func (d phase3Dialog) Select(context.Context, api.FileSelectionRequest) ([]string, error) {
	return append([]string{}, d.paths...), d.err
}

type phase3LibraryDialog struct{ root, artwork string }

func (d phase3LibraryDialog) Select(_ context.Context, q api.FileSelectionRequest) ([]string, error) {
	if q.Kind == "folder" {
		return []string{d.root}, nil
	}
	return []string{d.artwork}, nil
}

type phase3Analyser struct{}

func (phase3Analyser) Measure(context.Context, string, api.LoudnessMeasurementMetric) (float64, error) {
	return -20, nil
}

func awaitJob(t *testing.T, e *endpoint, j api.Job) api.Job {
	t.Helper()
	waitFor(t, func() bool {
		j = invoke[api.Job](t, e, "getJob", pathInput(j.JobId, nil))
		return j.Status != "queued" && j.Status != "running" && j.Status != "cancelling"
	})
	items := invoke[api.JobItemPage](t, e, "listJobItems", pathInput(j.JobId, nil))
	if j.Status != "succeeded" {
		t.Fatalf("job %s: %s items=%s", j.OperationId, jsonBytes(t, j), jsonBytes(t, items))
	}
	return j
}

func scannedLibrary(t *testing.T, tr transport) (*fixture, *endpoint, api.Track) {
	return scannedLibraryWithOptions(t, tr, server.APIRuntimeOptions{})
}

func scannedLibraryWithOptions(t *testing.T, tr transport, options server.APIRuntimeOptions) (*fixture, *endpoint, api.Track) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(path, []byte("fake audio bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	artworkPath := filepath.Join(dir, "cover.png")
	imageFile, err := os.Create(artworkPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(imageFile, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		imageFile.Close()
		t.Fatal(err)
	}
	if err := imageFile.Close(); err != nil {
		t.Fatal(err)
	}
	options.Phase3.Scanner = phase3Scanner{path}
	options.Phase3.FileDialog = phase3LibraryDialog{root: dir, artwork: artworkPath}
	options.Phase3.Analyser = phase3Analyser{}
	f := newFixture(t, options)
	e := newEndpoint(t, f, tr)
	local := e
	if !allows(t, tr, "scanLibrary") {
		local = newEndpoint(t, f, ipc)
	}
	selected := invoke[api.FileSelection](t, local, "selectLocalFiles", map[string]any{"body": api.FileSelectionRequest{Kind: "folder", Purpose: "libraryRoot"}})
	roots := invoke[api.LibraryRoots](t, local, "getLibraryRoots", map[string]any{})
	roots = invoke[api.LibraryRoots](t, local, "setLibraryRoots", map[string]any{"body": map[string]any{"expectedRevision": roots.Revision, "grantIds": []string{selected.Grants[0].GrantId}}})
	j := invoke[api.Job](t, local, "scanLibrary", map[string]any{"body": map[string]any{"rootIds": []string{roots.Roots[0].RootId}}})
	awaitJob(t, local, j)
	page := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
	if len(page.Items) != 1 {
		t.Fatalf("tracks=%d", len(page.Items))
	}
	return f, e, page.Items[0]
}

func TestPhase3LibraryJobs(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f, e, track := scannedLibrary(t, tr)
			e.subscribe(t, []string{"library"})
			album := invoke[api.Album](t, e, "getAlbum", pathInput(*track.AlbumId, nil))
			invoke[api.Artist](t, e, "getArtist", pathInput(track.Artists[0].ArtistId, nil))
			j := invoke[api.Job](t, e, "updateTrackMetadata", map[string]any{"body": map[string]any{"expectedRevision": fmt.Sprint(snapshot(t, f.repo).revision), "trackIds": []string{track.Id}, "patch": map[string]any{"title": map[string]any{"kind": "set", "value": "Updated"}}, "writeTags": false}})
			awaitJob(t, e, j)
			got := invoke[api.Track](t, e, "getTrack", pathInput(track.Id, nil))
			if got.Title != "Updated" {
				t.Fatal(got.Title)
			}
			local := e
			if !allows(t, tr, "importLocalFiles") {
				local = newEndpoint(t, f, ipc)
			}
			selection := invoke[api.FileSelection](t, local, "selectLocalFiles", map[string]any{"body": api.FileSelectionRequest{Kind: "file", Purpose: "import"}})
			imported := invoke[api.Job](t, local, "importLocalFiles", map[string]any{"body": api.LocalFileImport{Purpose: "artwork", GrantIds: []string{selection.Grants[0].GrantId}}})
			imported = awaitJob(t, local, imported)
			artworkItems := invoke[api.JobItemPage](t, local, "listJobItems", pathInput(imported.JobId, nil))
			if len(artworkItems.Items) != 1 || artworkItems.Items[0].Result == nil {
				t.Fatal("artwork import result missing")
			}
			art, err := artworkItems.Items[0].Result.AsArtworkImportItemResult()
			if err != nil {
				t.Fatal(err)
			}
			album = invoke[api.Album](t, e, "getAlbum", pathInput(album.Id, nil))
			j = invoke[api.Job](t, e, "setAlbumArtwork", pathInput(album.Id, map[string]any{"expectedRevision": album.Revision, "artworkId": map[string]any{"kind": "set", "value": art.ArtworkId}}))
			awaitJob(t, e, j)
			album = invoke[api.Album](t, e, "getAlbum", pathInput(album.Id, nil))
			if album.ArtworkId == nil || *album.ArtworkId != art.ArtworkId {
				t.Fatal("album artwork assignment lost")
			}
			j = invoke[api.Job](t, e, "setAlbumArtwork", pathInput(album.Id, map[string]any{"expectedRevision": album.Revision, "artworkId": map[string]any{"kind": "clear"}}))
			awaitJob(t, e, j)
			analysisEndpoint := e
			if !allows(t, tr, "analyseLoudness") {
				analysisEndpoint = newEndpoint(t, f, ipc)
			}
			j = invoke[api.Job](t, analysisEndpoint, "analyseLoudness", map[string]any{"body": api.LoudnessAnalysisCreate{TrackIds: []string{track.Id}, Metric: "integratedLufs"}})
			awaitJob(t, analysisEndpoint, j)
			measurements := invoke[api.LoudnessPage](t, e, "listLoudness", map[string]any{})
			if len(measurements.Items) != 1 || measurements.Items[0].Value != -20 {
				t.Fatal(measurements.Items)
			}
			j = invoke[api.Job](t, e, "deleteTracks", map[string]any{"body": api.TrackDeletion{ExpectedRevision: fmt.Sprint(snapshot(t, f.repo).revision), TrackIds: []string{track.Id}, Mode: "removeMembership"}})
			awaitJob(t, e, j)
			if len(invoke[api.TrackPage](t, e, "listTracks", map[string]any{}).Items) != 0 {
				t.Fatal("track retained")
			}
			select {
			case raw := <-e.frames:
				validateHTTPResponse(t, "subscribeEvents", 200, raw)
				if decodeDTO[api.EventEnvelope](t, raw).Kind != "library.changed" {
					t.Fatal("library event missing")
				}
			default:
				t.Fatal("library event missing")
			}
		})
	}
}

func TestPhase3Playlists(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			_, e, track := scannedLibrary(t, tr)
			e.subscribe(t, []string{"library"})
			p := invoke[api.Playlist](t, e, "createPlaylist", map[string]any{"body": api.PlaylistCreate{Title: "Playlist"}})
			p = invoke[api.Playlist](t, e, "addPlaylistEntries", pathInput(p.Id, map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{track.Id, track.Id}}}))
			entries := invoke[api.PlaylistEntryPage](t, e, "listPlaylistEntries", pathInput(p.Id, nil))
			ids := []string{entries.Items[1].EntryId, entries.Items[0].EntryId}
			old := p.Revision
			p = invoke[api.Playlist](t, e, "setPlaylistEntryOrder", pathInput(p.Id, api.PlaylistEntryOrder{ExpectedRevision: p.Revision, EntryIds: ids}))
			entries = invoke[api.PlaylistEntryPage](t, e, "listPlaylistEntries", pathInput(p.Id, nil))
			if entries.Items[0].EntryId != ids[0] {
				t.Fatal("order lost")
			}
			s := invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": api.PlaybackSessionCreate{TargetDeviceId: devicePrincipal().DeviceID}})
			r := e.call(t, "replaceQueue", "stale-playlist", jsonBytes(t, pathInput(s.SessionId, map[string]any{"expectedRevision": s.Revision, "source": map[string]any{"kind": "playlist", "id": p.Id, "revision": old}})))
			requireCode(t, r, "precondition_failed")
			invoke[api.Playlist](t, e, "getPlaylist", pathInput(p.Id, nil))
			invoke[api.PlaylistPage](t, e, "listPlaylists", map[string]any{})
			invoke[api.PlaylistRecommendationPage](t, e, "listPlaylistRecommendations", map[string]any{})
			p = invoke[api.Playlist](t, e, "updatePlaylist", pathInput(p.Id, map[string]any{"expectedRevision": p.Revision, "title": map[string]any{"kind": "set", "value": "Renamed"}}))
			invoke[api.MutationReceipt](t, e, "deletePlaylist", pathInput(p.Id, map[string]any{"expectedRevision": p.Revision}))
			for range 5 {
				select {
				case raw := <-e.frames:
					validateHTTPResponse(t, "subscribeEvents", 200, raw)
					if decodeDTO[api.EventEnvelope](t, raw).Kind != "library.playlistChanged" {
						t.Fatal("wrong playlist event")
					}
				case <-timeAfter():
					t.Fatal("playlist event missing")
				}
			}
		})
	}
}
