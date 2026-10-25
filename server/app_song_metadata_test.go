package server

import (
	"bytes"
	"context"
	"go.senan.xyz/taglib"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/store"
)

func metadataFields(values map[string]string) map[string]*string {
	out := map[string]*string{}
	for k, v := range values {
		value := v
		out[k] = &value
	}
	return out
}
func metadataSample(t *testing.T, ext, codec string) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	p := filepath.Join(t.TempDir(), "sample."+ext)
	out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.3", "-c:a", codec, "-metadata", "title=元の曲", "-metadata", "artist=元の歌手", "-y", p).CombinedOutput()
	if err != nil {
		t.Fatalf("sample: %v %s", err, out)
	}
	return p
}
func metadataLibrary(t *testing.T, songs ...map[string]interface{}) {
	t.Helper()
	newTempUserDataStore(t)
	t.Setenv("TMPDIR", t.TempDir())
	if err := store.Instance.Save("library", songs); err != nil {
		t.Fatal(err)
	}
}
func TestMetadataRoundTrip(t *testing.T) {
	for _, tc := range []struct{ ext, codec string }{{"mp3", "libmp3lame"}, {"flac", "flac"}, {"m4a", "aac"}, {"m4a", "alac"}, {"ogg", "libvorbis"}, {"opus", "libopus"}} {
		t.Run(tc.ext+tc.codec, func(t *testing.T) {
			p := metadataSample(t, tc.ext, tc.codec)
			metadataLibrary(t, map[string]interface{}{"id": "stable", "path": p, "title": "library"})
			a := &App{}
			fields := metadataFields(map[string]string{"title": "日本語の曲", "artist": "歌手一 / 歌手二", "album": "新アルバム", "albumArtist": "連名", "year": "2026", "genre": "音楽", "composer": "作曲者", "trackNumber": "3", "trackTotal": "12", "discNumber": "2", "discTotal": "4"})
			result, err := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"stable"}, Fields: fields})
			if err != nil || len(result.Updated) != 1 || len(result.Failed) != 0 {
				t.Fatalf("update: %+v %v", result, err)
			}
			snapshot, err := a.GetSongMetadata([]string{"stable"})
			if err != nil {
				t.Fatal(err)
			}
			s := snapshot.Songs[0]
			for k, v := range fields {
				if s.FileTags[k] != *v || s.Library[k] != *v || s.Mismatch[k] {
					t.Errorf("%s: %+v", k, s)
				}
			}
			lib, _ := store.Instance.LoadSlice("library")
			m := lib[0].(map[string]interface{})
			if m["id"] != "stable" || m["path"] != p || m["metadataRevision"] != float64(1) {
				t.Fatalf("identity/revision: %+v", m)
			}
			scanned := scanner.ScanLibrary([]string{p}, "").Songs[0]
			if scanned.TrackTotal != 12 || scanned.DiscTotal != 4 || scanned.Composer != "作曲者" {
				t.Fatalf("scan: %+v", scanned)
			}
			result, err = a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"stable"}, Fields: metadataFields(map[string]string{"composer": ""})})
			if err != nil || len(result.Updated) != 1 {
				t.Fatalf("clear: %+v %v", result, err)
			}
		})
	}
}
func TestMetadataLibraryOnlyRemoteAndEvents(t *testing.T) {
	p := metadataSample(t, "wav", "pcm_s16le")
	before, _ := os.ReadFile(p)
	metadataLibrary(t, map[string]interface{}{"id": "wav", "path": p}, map[string]interface{}{"id": "yt", "type": "youtube", "path": "https://youtu.be/test"}, map[string]interface{}{"id": "remote", "syncAvailability": "remote"})
	events := []string{}
	payloads := []interface{}{}
	a := &App{ctx: context.Background(), playCountsEmitter: func(_ context.Context, n string, data interface{}) {
		events = append(events, n)
		payloads = append(payloads, data)
	}}
	r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"wav", "yt", "remote"}, Fields: metadataFields(map[string]string{"title": "編集"})})
	if e != nil || len(r.LibraryOnly) != 2 || len(r.Failed) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("wav touched")
	}
	if !reflect.DeepEqual(events, []string{"song-metadata-progress", "song-metadata-progress", "song-metadata-progress", "song-metadata-changed"}) {
		t.Fatal(events)
	}
	for i := 0; i < 3; i++ {
		if !reflect.DeepEqual(payloads[i], map[string]interface{}{"current": i + 1, "total": 3, "title": ""}) {
			t.Fatal(payloads[i])
		}
	}
	if !reflect.DeepEqual(payloads[3], map[string]interface{}{"songIds": []string{"wav", "yt"}}) {
		t.Fatal(payloads[3])
	}
}
func TestMetadataLibraryOnlySnapshotAfterEdit(t *testing.T) {
	p := metadataSample(t, "wav", "pcm_s16le")
	metadataLibrary(t,
		map[string]interface{}{"id": "wav", "path": p, "artwork": map[string]interface{}{"full": "album.webp"}},
		map[string]interface{}{"id": "yt", "type": "youtube", "path": "https://youtu.be/test", "artwork": "thumbnail"},
	)
	a := &App{}
	result, err := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"wav", "yt"}, Fields: metadataFields(map[string]string{"title": "編集した曲", "artist": "編集した歌手"})})
	if err != nil || len(result.LibraryOnly) != 2 || len(result.Failed) != 0 {
		t.Fatalf("update: %+v %v", result, err)
	}
	snapshot, err := a.GetSongMetadata([]string{"wav", "yt"})
	if err != nil || len(snapshot.Songs) != 2 {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	for _, song := range snapshot.Songs {
		if song.TagWritable || song.Library["title"] != "編集した曲" || song.Library["artist"] != "編集した歌手" {
			t.Errorf("library-only edit: %+v", song)
		}
		if song.SongID == "wav" && song.FileTags["title"] != "元の曲" {
			t.Errorf("file tags: %+v", song.FileTags)
		}
		for key, mismatch := range song.Mismatch {
			if mismatch {
				t.Errorf("%s: unexpected %s mismatch", song.SongID, key)
			}
		}
	}
}

func TestMetadataReloadRefusesLibraryOnly(t *testing.T) {
	p := metadataSample(t, "wav", "pcm_s16le")
	metadataLibrary(t,
		map[string]interface{}{"id": "wav", "path": p, "title": "編集した曲", "metadataRevision": 3, "artwork": map[string]interface{}{"full": "album.webp"}},
		map[string]interface{}{"id": "yt", "type": "youtube", "path": "https://youtu.be/test", "title": "動画"},
	)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	libraryBefore, err := os.ReadFile(store.Instance.GetPath("library"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := (&App{}).ReloadSongTagsFromFile([]string{"wav", "yt"})
	if err != nil || len(result.Updated) != 0 || len(result.LibraryOnly) != 0 || len(result.Failed) != 2 {
		t.Fatalf("reload: %+v %v", result, err)
	}
	for i, id := range []string{"wav", "yt"} {
		if result.Failed[i].SongID != id || result.Failed[i].Error != "この曲はファイルのタグを読み直せません。" {
			t.Errorf("failure: %+v", result.Failed[i])
		}
	}
	libraryAfter, err := os.ReadFile(store.Instance.GetPath("library"))
	if err != nil || !bytes.Equal(libraryBefore, libraryAfter) {
		t.Fatalf("reload changed library: %v", err)
	}
	after, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("reload changed file: %v", err)
	}
	items, err := store.Instance.LoadSlice("library")
	if err != nil || items[0].(map[string]interface{})["title"] != "編集した曲" {
		t.Fatalf("cached library: %+v %v", items, err)
	}
}

func TestMetadataArtworkMismatch(t *testing.T) {
	for _, tc := range []struct {
		name       string
		embedded   bool
		libraryArt bool
		mismatch   bool
	}{
		{"album-shared", false, true, false},
		{"file-only", true, false, true},
		{"both", true, true, false},
		{"neither", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := metadataSample(t, "flac", "flac")
			cover, data := metadataImage(t, color.RGBA{R: 255, A: 255})
			if tc.embedded {
				if err := taglib.WriteImage(p, data); err != nil {
					t.Fatal(err)
				}
			}
			song := map[string]interface{}{"id": "one", "path": p, "title": "元の曲", "artist": "元の歌手", "album": "Album"}
			if tc.libraryArt {
				song["artwork"] = map[string]interface{}{"full": cover}
			}
			metadataLibrary(t, song)
			snapshot, err := (&App{}).GetSongMetadata([]string{"one"})
			if err != nil || len(snapshot.Songs) != 1 {
				t.Fatalf("snapshot: %+v %v", snapshot, err)
			}
			s := snapshot.Songs[0]
			if !s.TagWritable || s.FileHasArtwork != tc.embedded || (s.Artwork != nil) != tc.libraryArt || s.Mismatch["artwork"] != tc.mismatch {
				t.Fatalf("artwork mismatch: %+v", s)
			}
		})
	}
}

func TestMetadataSnapshotReloadBusyAndRefusal(t *testing.T) {
	p := metadataSample(t, "m4a", "aac")
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "title": "stale"}, map[string]interface{}{"id": "two", "type": "youtube", "title": "other"})
	a := &App{}
	s, e := a.GetSongMetadata([]string{"one", "two"})
	if e != nil || !s.Merged["title"].Mixed || !s.Songs[0].Mismatch["title"] {
		t.Fatalf("%+v %v", s, e)
	}
	before, _ := os.ReadFile(p)
	r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Artwork: &ArtworkChange{Mode: "remove"}})
	if e != nil || len(r.Failed) != 1 || r.Failed[0].Error != "この形式ではジャケットの削除に対応していません。" {
		t.Fatalf("%+v %v", r, e)
	}
	release, err := reserveMetadataPaths(p)
	if err != nil {
		t.Fatal(err)
	}
	r, e = a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "busy"})})
	release()
	if e != nil || len(r.Failed) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("refusal touched original")
	}
	r, e = a.ReloadSongTagsFromFile([]string{"one"})
	if e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	s, _ = a.GetSongMetadata([]string{"one"})
	if s.Songs[0].Library["title"] != "元の曲" || s.Songs[0].Mismatch["title"] {
		t.Fatal(s)
	}
}
func TestMetadataVerificationFailurePreservesOriginal(t *testing.T) {
	p := metadataSample(t, "flac", "flac")
	before, _ := os.ReadFile(p)
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p})
	original := metadataVerify
	metadataVerify = func(string, map[string][]string, metadataAudio, []byte, bool) error { panic("verification failure") }
	t.Cleanup(func() { metadataVerify = original })
	r, e := (&App{}).UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "changed"})})
	if e != nil || len(r.Failed) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("original changed")
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatal("temporary file leaked", entries)
	}
}
func TestMetadataImportInPlaceRegression(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "old.flac")
	if err := os.WriteFile(p, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	first := scanner.Song{ID: "stable", Path: p, Album: "old", AlbumArtist: "old"}
	one := importSongsToLibrary([]scanner.Song{first}, root)
	first.Album = "new"
	first.AlbumArtist = "new"
	two := importSongsToLibrary([]scanner.Song{first}, root)
	if len(one) != 1 || len(two) != 1 || two[0].ID != "stable" || two[0].Path != p {
		t.Fatalf("%+v %+v", one, two)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("1 to 2 duplication", entries)
	}
}

func metadataImage(t *testing.T, c color.RGBA) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "cover.png")
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return p, buf.Bytes()
}
func TestMetadataArtworkRoundTrip(t *testing.T) {
	for _, tc := range []struct{ ext, codec string }{{"mp3", "libmp3lame"}, {"flac", "flac"}, {"m4a", "aac"}, {"ogg", "libvorbis"}, {"opus", "libopus"}} {
		t.Run(tc.ext, func(t *testing.T) {
			p := metadataSample(t, tc.ext, tc.codec)
			metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "album": "Album", "artist": "Artist"})
			a := &App{}
			cover, data := metadataImage(t, color.RGBA{R: 255, A: 255})
			r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Artwork: &ArtworkChange{Mode: "replace", Path: cover}})
			if e != nil || len(r.Updated) != 1 {
				t.Fatalf("%+v %v", r, e)
			}
			embedded, e := taglib.ReadImage(p)
			if e != nil || !bytes.Equal(embedded, data) {
				t.Fatal("image mismatch", e)
			}
			items, _ := store.Instance.LoadSlice("library")
			old := artworkPathFromSong(items[0].(map[string]interface{}))
			cover, data = metadataImage(t, color.RGBA{B: 255, A: 255})
			r, e = a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Artwork: &ArtworkChange{Mode: "replace", Path: cover}})
			if e != nil || len(r.Updated) != 1 {
				t.Fatalf("replace: %+v %v", r, e)
			}
			items, _ = store.Instance.LoadSlice("library")
			if reflect.DeepEqual(old, artworkPathFromSong(items[0].(map[string]interface{}))) {
				t.Fatal("replacement reused stale artwork")
			}
			embedded, _ = taglib.ReadImage(p)
			if !bytes.Equal(embedded, data) {
				t.Fatal("replacement mismatch")
			}
			if tc.ext == "m4a" {
				return
			}
			// Removal must clear every embedded cover, including additional pictures.
			if err := taglib.WriteImageOptions(p, data, 1, "Back Cover", "", "image/png"); err != nil {
				t.Fatal(err)
			}
			r, e = a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Artwork: &ArtworkChange{Mode: "remove"}})
			if e != nil || len(r.Updated) != 1 {
				t.Fatalf("remove: %+v %v", r, e)
			}
			props, e := taglib.ReadProperties(p)
			if e != nil || len(props.Images) != 0 {
				t.Fatalf("remaining covers: %+v %v", props, e)
			}
			items, _ = store.Instance.LoadSlice("library")
			if items[0].(map[string]interface{})["artwork"] != nil {
				t.Fatal("library cover remained")
			}
		})
	}
}
func TestMetadataPartialTagsAndExternalImport(t *testing.T) {
	for _, tc := range []struct{ ext, codec string }{{"mp3", "libmp3lame"}, {"flac", "flac"}, {"m4a", "aac"}, {"ogg", "libvorbis"}, {"opus", "libopus"}} {
		t.Run(tc.ext, func(t *testing.T) {
			p := metadataSample(t, tc.ext, tc.codec)
			metadataLibrary(t, map[string]interface{}{"id": "one", "path": p})
			tags := map[string][]string{"ARTIST": {"First", "Second"}, "COMPOSER": {"Composer"}, "ALBUMARTIST": {"Library artist"}, "REPLAYGAIN_TRACK_GAIN": {"-3 dB"}}
			if err := taglib.WriteTags(p, tags, 0); err != nil {
				t.Fatal(err)
			}
			before, _ := taglib.ReadTags(p)
			a := &App{}
			for _, fields := range []map[string]string{{"title": "変更", "trackNumber": "3", "trackTotal": "12"}, {"trackNumber": "4"}, {"trackTotal": "15"}, {"trackTotal": ""}, {"trackNumber": ""}, {"composer": ""}} {
				r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(fields)})
				if e != nil || len(r.Updated) != 1 {
					t.Fatalf("%v: %+v %v", fields, r, e)
				}
				after, _ := taglib.ReadTags(p)
				if !reflect.DeepEqual(before["ARTIST"], after["ARTIST"]) || !reflect.DeepEqual(before["REPLAYGAIN_TRACK_GAIN"], after["REPLAYGAIN_TRACK_GAIN"]) {
					t.Fatal("untouched tags changed", after)
				}
			}
			root := t.TempDir()
			scan := scanner.ScanLibrary([]string{p}, "")
			first := importSongsToLibrary(scan.Songs, root)
			second := importSongsToLibrary(scan.Songs, root)
			if len(first) != 1 || len(second) != 1 || first[0].Path != second[0].Path {
				t.Fatal(first, second)
			}
			// An externally edited original has no provenance link and remains a separate import.
			scan.Songs[0].Album = "Externally changed"
			third := importSongsToLibrary(scan.Songs, root)
			if len(third) != 1 || third[0].Path == first[0].Path {
				t.Fatal(third)
			}
		})
	}
}
func TestMetadataEmptySnapshot(t *testing.T) {
	metadataLibrary(t)
	s, e := (&App{}).GetSongMetadata(nil)
	if e != nil || len(s.Songs) != 0 {
		t.Fatalf("%+v %v", s, e)
	}
}
func TestMetadataLazyScan(t *testing.T) {
	if os.Getenv("UX_METADATA_LAZY_CHILD") == "1" {
		p := metadataSample(t, "flac", "flac")
		if got := scanner.ScanLibrary([]string{p}, ""); got.Count != 1 {
			t.Fatal(got)
		}
		if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "go-taglib-wasm-*")); len(matches) != 0 {
			t.Fatal("scan initialised taglib", matches)
		}
		return
	}
	tmp := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMetadataLazyScan$", "-test.count=1")
	cmd.Env = append(os.Environ(), "UX_METADATA_LAZY_CHILD=1", "TMPDIR="+tmp)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, out)
	}
}
func TestMetadataManagedRescanKeepsSingleSong(t *testing.T) {
	p := metadataSample(t, "flac", "flac")
	metadataLibrary(t, map[string]interface{}{"id": "stable", "path": p, "album": "old"})
	if err := store.Instance.Save("settings", map[string]interface{}{"libraryPath": filepath.Dir(p)}); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"stable"}, Fields: metadataFields(map[string]string{"album": "changed", "albumArtist": "changed"})}); e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	a.ScanLibrary([]string{filepath.Dir(p)})
	items, e := store.Instance.LoadSlice("library")
	if e != nil || len(items) != 1 || items[0].(map[string]interface{})["id"] != "stable" {
		t.Fatalf("%+v %v", items, e)
	}
}
func TestMetadataSymlinkPreservesLocationAndMode(t *testing.T) {
	p := metadataSample(t, "flac", "flac")
	if err := os.Chmod(p, 0640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.flac")
	if e := os.Symlink(p, link); e != nil {
		t.Skip(e)
	}
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": link})
	r, e := (&App{}).UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "変更"})})
	if e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	target, e := os.Readlink(link)
	if e != nil || target != p {
		t.Fatalf("symlink replaced: %s %v", target, e)
	}
	info, e := os.Stat(p)
	if e != nil || info.Mode().Perm() != 0640 {
		t.Fatal(info, e)
	}
}
func TestMetadataBusyRegistryAliasesAndDirectories(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "future.flac")
	release, e := reserveMetadataPaths(root)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := reserveMetadataPaths(path); e == nil {
		r()
		t.Fatal("directory conflict missed")
	}
	release()
	release, e = reserveMetadataPaths(path)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := reserveMetadataPaths(root); e == nil {
		r()
		t.Fatal("reverse conflict missed")
	}
	release()
	if r, e := reserveMetadataPaths(path); e != nil {
		t.Fatal(e)
	} else {
		r()
	}
}

func TestMetadataArtworkReattachesOnAlbumChange(t *testing.T) {
	p := metadataSample(t, "flac", "flac")
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "album": "old", "albumartist": "old"})
	cover, _ := metadataImage(t, color.RGBA{G: 255, A: 255})
	a := &App{}
	r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Artwork: &ArtworkChange{Mode: "replace", Path: cover}})
	if e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	items, _ := store.Instance.LoadSlice("library")
	old := artworkPathFromSong(items[0].(map[string]interface{}))
	r, e = a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"album": "new", "albumArtist": "new"})})
	if e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	items, _ = store.Instance.LoadSlice("library")
	art := artworkPathFromSong(items[0].(map[string]interface{}))
	if reflect.DeepEqual(old, art) {
		t.Fatal("old album artwork key retained")
	}
	full := art.(map[string]interface{})["full"].(string)
	if _, e := os.Stat(filepath.Join(filepath.Dir(store.Instance.GetPath("library")), "Artworks", full)); e != nil {
		t.Fatal(e)
	}
}
func TestMetadataInvalidInputAndCorruptAudio(t *testing.T) {
	p := filepath.Join(t.TempDir(), "corrupt.mp3")
	original := []byte("invalid MPEG data")
	if e := os.WriteFile(p, original, 0600); e != nil {
		t.Fatal(e)
	}
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "title": "keep"})
	a := &App{}
	r, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "changed"})})
	if e != nil || len(r.Failed) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	for _, fields := range []map[string]string{{"unknown": "x"}, {"year": "invalid"}, {"trackNumber": "-1"}, {"title": "invalid\x00value"}} {
		_, e := a.UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(fields)})
		if e == nil {
			t.Fatal("invalid request accepted", fields)
		}
	}
	data, _ := os.ReadFile(p)
	if !bytes.Equal(data, original) {
		t.Fatal("corrupt original touched")
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatal(entries)
	}
}
func TestMetadataReaderVerificationFailurePreservesOriginal(t *testing.T) {
	p := metadataSample(t, "mp3", "libmp3lame")
	before, _ := os.ReadFile(p)
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p})
	original := metadataVerify
	metadataVerify = func(path string, tags map[string][]string, audio metadataAudio, data []byte, check bool) error {
		if err := taglib.WriteTags(path, map[string][]string{"TITLE": {"wrong"}}, 0); err != nil {
			return err
		}
		return metadataVerifyFile(path, tags, audio, data, check)
	}
	t.Cleanup(func() { metadataVerify = original })
	r, e := (&App{}).UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "intended"})})
	if e != nil || len(r.Failed) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("original touched")
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatal("temporary file leaked", entries)
	}
}
func TestMetadataNilFieldsAndNumberCounterpart(t *testing.T) {
	p := metadataSample(t, "mp3", "libmp3lame")
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "title": "library"})
	if err := taglib.WriteTags(p, map[string][]string{"TRACKNUMBER": {"3/12"}}, 0); err != nil {
		t.Fatal(err)
	}
	fields := metadataFields(map[string]string{"trackNumber": "4"})
	fields["title"] = nil
	r, e := (&App{}).UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: fields})
	if e != nil || len(r.Updated) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	tags, e := taglib.ReadTags(p)
	if e != nil || tags["TRACKNUMBER"][0] != "4/12" || tags["TITLE"][0] != "元の曲" {
		t.Fatal(tags, e)
	}
	items, _ := store.Instance.LoadSlice("library")
	if items[0].(map[string]interface{})["title"] != "library" {
		t.Fatal(items)
	}
}

func TestMetadataLibrarySaveFailureRestoresFiles(t *testing.T) {
	p := metadataSample(t, "flac", "flac")
	before, _ := os.ReadFile(p)
	metadataLibrary(t, map[string]interface{}{"id": "one", "path": p, "title": "old"})
	if _, e := store.Instance.LoadSlice("library"); e != nil {
		t.Fatal(e)
	}
	library := store.Instance.GetPath("library")
	if e := os.Remove(library); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(library, 0700); e != nil {
		t.Fatal(e)
	}
	r, e := (&App{}).UpdateSongMetadata(SongMetadataUpdate{SongIDs: []string{"one"}, Fields: metadataFields(map[string]string{"title": "changed"})})
	if e == nil || len(r.Updated) != 0 || len(r.Failed) != 1 {
		t.Errorf("save failure: %+v %v", r, e)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Error("file changed despite library save failure")
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Error("temporary file leaked", entries)
	}
	items, _ := store.Instance.LoadSlice("library")
	if items[0].(map[string]interface{})["title"] != "old" {
		t.Fatal("cache changed", items)
	}
}

func TestMetadataScannerIgnoresTransactionCopies(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".ux-metadata-working.flac", ".ux-metadata-backup-file"} {
		if e := os.WriteFile(filepath.Join(root, name), []byte("private transaction data"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if scan := scanner.ScanLibrary([]string{root}, ""); scan.Count != 0 {
		t.Fatal("transaction copy scanned", scan)
	}
}
