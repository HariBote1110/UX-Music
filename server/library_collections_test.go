package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLibraryCollectionsParity(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "library_collections", "fixture_songs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var songs []map[string]interface{}
	if err := json.Unmarshal(fixture, &songs); err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile(filepath.Join("testdata", "library_collections", "golden.json"))
	if os.IsNotExist(err) {
		t.Skip("TypeScript golden missing: run UX_WRITE_GOLDEN=1 npx vitest run js/core/library-model.golden.test.ts in src/renderer")
	}
	if err != nil {
		t.Fatal(err)
	}
	var expected struct {
		Albums []struct {
			Key, Title, Artist, ArtworkFull string
			SongIDs                         []string `json:"songIds"`
		} `json:"albums"`
		Artists []struct {
			Name, ArtworkFull string
			SongIDs           []string `json:"songIds"`
			AlbumKeys         []string `json:"albumKeys"`
		} `json:"artists"`
	}
	if err := json.Unmarshal(golden, &expected); err != nil {
		t.Fatal(err)
	}
	want := LibraryCollections{Albums: make([]LibraryAlbum, 0), Artists: make([]LibraryArtist, 0)}
	for _, album := range expected.Albums {
		want.Albums = append(want.Albums, LibraryAlbum{Key: album.Key, Title: album.Title, Artist: album.Artist, ArtworkID: hashStemFromArtworkFilename(album.ArtworkFull), SongIDs: album.SongIDs})
	}
	for _, artist := range expected.Artists {
		want.Artists = append(want.Artists, LibraryArtist{Name: artist.Name, ArtworkID: hashStemFromArtworkFilename(artist.ArtworkFull), SongIDs: artist.SongIDs, AlbumKeys: artist.AlbumKeys})
	}
	got := buildLibraryCollections(songs)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("collections differ\ngot: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestLibraryCollectionsFocused(t *testing.T) {
	// library-model.ts:185-208,227-245: albumartist takes precedence, and distinct values become Various Artists.
	songs := []map[string]interface{}{{"id": "a", "album": "X", "artist": "A", "albumartist": " P "}, {"id": "b", "album": "X", "artist": "B", "albumartist": "P"}, {"id": "c", "album": "Y", "artist": "A"}, {"id": "d", "album": "Y", "artist": "B"}}
	got := buildLibraryCollections(songs)
	if got.Albums[0].Artist != "P" || got.Albums[1].Artist != "Various Artists" {
		t.Fatalf("representative artists: %+v", got.Albums)
	}

	// library-model.ts:199-215: multiple albumartist values win over the individual artist tags.
	songs = []map[string]interface{}{{"id": "a", "album": "Z", "artist": "Solo", "albumartist": "First"}, {"id": "b", "album": "Z", "artist": "Solo", "albumartist": "Second"}}
	got = buildLibraryCollections(songs)
	if got.Albums[0].Artist != "Various Artists" {
		t.Fatalf("multiple album artists: %+v", got.Albums)
	}

	// library-model.ts:130-144: any positive custom order selects stable custom sorting; otherwise disc and track sort stably.
	songs = []map[string]interface{}{{"id": "a", "album": "X", "customOrder": float64(2)}, {"id": "b", "album": "X"}, {"id": "c", "album": "X", "customOrder": float64(1)}, {"id": "d", "album": "Y", "discNumber": float64(2)}, {"id": "e", "album": "Y", "discNumber": float64(1), "trackNumber": float64(2)}, {"id": "f", "album": "Y", "discNumber": float64(1), "trackNumber": float64(2)}}
	got = buildLibraryCollections(songs)
	if !reflect.DeepEqual(got.Albums[0].SongIDs, []string{"c", "a", "b"}) || !reflect.DeepEqual(got.Albums[1].SongIDs, []string{"e", "f", "d"}) {
		t.Fatalf("song order: %+v", got.Albums)
	}

	// library-model.ts:12-14,183,308: path supplies a missing id; sourceURL excludes YouTube songs without changing the input.
	songs = []map[string]interface{}{{"path": "/a.flac", "album": "X"}, {"id": "video", "sourceURL": "https://example.test", "album": "X"}}
	got = buildLibraryCollections(songs)
	if !reflect.DeepEqual(got.Albums[0].SongIDs, []string{"/a.flac"}) || len(got.Artists) != 1 {
		t.Fatalf("fallback or exclusion: %+v", got)
	}
	if _, exists := songs[0]["id"]; exists {
		t.Fatal("input song mutated")
	}
	// library-model.ts:180-181,306-307: empty groups remain empty JSON arrays.
	empty, err := json.Marshal(buildLibraryCollections(nil))
	if err != nil || string(empty) != `{"albums":[],"artists":[]}` {
		t.Fatalf("empty collections: %s, %v", empty, err)
	}

}
