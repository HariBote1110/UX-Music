// Package fixture generates a synthetic legacy data folder at run time. Nothing
// binary is committed: audio, artwork and JSON are all produced by code, in the
// layout the legacy app wrote, so the product's one-time migration runs on it.
package fixture

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Track is one synthetic song. Stem is both the audio file name (without
// extension) and the lyrics file name, so the stem lookup of the migration is exercised.
type Track struct {
	ID          string
	Title       string
	Artist      string
	Album       string
	Stem        string
	TrackNumber int
	FrequencyHz float64
}

// Path is the audio path as written into library.json, relative to the legacy data folder.
func (t Track) Path() string { return "Music/" + t.Stem + ".wav" }

// Playlist is one Playlists/<Title>.m3u8 file listing track IDs in order.
type Playlist struct {
	Title    string
	TrackIDs []string
}

// Spec is the full synthetic dataset.
type Spec struct {
	Tracks    []Track
	Playlists []Playlist
	Artworks  []string
}

// Manifest reports what Generate wrote, so callers can assert against it.
type Manifest struct {
	DataDir       string
	MusicDir      string
	TrackCount    int
	AlbumCount    int
	ArtistCount   int
	PlaylistCount int
	LyricsCount   int
	ArtworkCount  int
}

const (
	sampleRate     = 22050
	clipSeconds    = 1
	artworkEdgePx  = 8
	legacyMusicDir = "Music"
)

// Definition returns the fixed dataset: 6 tracks over 2 albums and 2 artists,
// one playlist and one artwork.
func Definition() Spec {
	tracks := []Track{
		{ID: "fixture-track-01", Title: "Alpha One", Artist: "Artist A", Album: "Album Alpha", Stem: "alpha-01", TrackNumber: 1, FrequencyHz: 220},
		{ID: "fixture-track-02", Title: "Alpha Two", Artist: "Artist A", Album: "Album Alpha", Stem: "alpha-02", TrackNumber: 2, FrequencyHz: 330},
		{ID: "fixture-track-03", Title: "Alpha Three", Artist: "Artist A", Album: "Album Alpha", Stem: "alpha-03", TrackNumber: 3, FrequencyHz: 440},
		{ID: "fixture-track-04", Title: "Beta One", Artist: "Artist B", Album: "Album Beta", Stem: "beta-01", TrackNumber: 1, FrequencyHz: 550},
		{ID: "fixture-track-05", Title: "Beta Two", Artist: "Artist B", Album: "Album Beta", Stem: "beta-02", TrackNumber: 2, FrequencyHz: 660},
		{ID: "fixture-track-06", Title: "Beta Three", Artist: "Artist B", Album: "Album Beta", Stem: "beta-03", TrackNumber: 3, FrequencyHz: 770},
	}
	return Spec{
		Tracks: tracks,
		Playlists: []Playlist{
			{Title: "Fixture Mix", TrackIDs: []string{"fixture-track-01", "fixture-track-04", "fixture-track-02", "fixture-track-06"}},
		},
		Artworks: []string{"cover.png"},
	}
}

// Generate writes the legacy layout under dir and returns its manifest.
func Generate(dir string) (Manifest, error) {
	spec := Definition()
	byID := map[string]Track{}
	for _, tr := range spec.Tracks {
		byID[tr.ID] = tr
	}
	musicDir := filepath.Join(dir, legacyMusicDir)
	for _, sub := range []string{legacyMusicDir, "Playlists", "Lyrics", "Artworks"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return Manifest{}, err
		}
	}
	entries := make([]map[string]any, 0, len(spec.Tracks))
	for _, tr := range spec.Tracks {
		if err := writeWAV(filepath.Join(dir, filepath.FromSlash(tr.Path())), tr.FrequencyHz); err != nil {
			return Manifest{}, err
		}
		lrc := fmt.Sprintf("[00:00.00]%s\n[00:00.50]synthetic line for %s\n", tr.Title, tr.ID)
		if err := os.WriteFile(filepath.Join(dir, "Lyrics", tr.Stem+".lrc"), []byte(lrc), 0o644); err != nil {
			return Manifest{}, err
		}
		entries = append(entries, map[string]any{
			"id":          tr.ID,
			"path":        tr.Path(),
			"title":       tr.Title,
			"artist":      tr.Artist,
			"album":       tr.Album,
			"albumartist": tr.Artist,
			"trackNumber": tr.TrackNumber,
			"duration":    clipSeconds,
			"fileType":    ".wav",
			"fileSize":    clipSeconds*sampleRate*2 + 44,
			"sampleRate":  sampleRate,
			"bitDepth":    16,
			"type":        "file",
			"year":        2024,
		})
	}
	if err := writeJSON(filepath.Join(dir, "library.json"), entries); err != nil {
		return Manifest{}, err
	}
	for _, p := range spec.Playlists {
		lines := []string{"#EXTM3U"}
		for _, id := range p.TrackIDs {
			tr := byID[id]
			// Legacy writer format: "#EXTINF:<seconds>,<artist> - <title>" before each path.
			lines = append(lines, fmt.Sprintf("#EXTINF:%d,%s - %s", clipSeconds, tr.Artist, tr.Title), tr.Path())
		}
		if err := os.WriteFile(filepath.Join(dir, "Playlists", p.Title+".m3u8"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			return Manifest{}, err
		}
	}
	for _, name := range spec.Artworks {
		if err := writePNG(filepath.Join(dir, "Artworks", name)); err != nil {
			return Manifest{}, err
		}
	}
	if err := writeJSON(filepath.Join(dir, "settings.json"), map[string]any{"libraryPath": musicDir}); err != nil {
		return Manifest{}, err
	}
	return Manifest{
		DataDir:       dir,
		MusicDir:      musicDir,
		TrackCount:    len(spec.Tracks),
		AlbumCount:    distinct(spec.Tracks, func(t Track) string { return t.Album }),
		ArtistCount:   distinct(spec.Tracks, func(t Track) string { return t.Artist }),
		PlaylistCount: len(spec.Playlists),
		LyricsCount:   len(spec.Tracks),
		ArtworkCount:  len(spec.Artworks),
	}, nil
}

func distinct(tracks []Track, key func(Track) string) int {
	seen := map[string]bool{}
	for _, tr := range tracks {
		seen[key(tr)] = true
	}
	return len(seen)
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

// writeWAV writes a mono 16-bit PCM sine tone of clipSeconds.
func writeWAV(path string, freq float64) error {
	n := clipSeconds * sampleRate
	data := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := 0.3 * math.Sin(2*math.Pi*freq*float64(i)/sampleRate)
		binary.LittleEndian.PutUint16(data[i*2:], uint16(int16(v*math.MaxInt16)))
	}
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))  // block align
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16)) // bits per sample
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func writePNG(path string) error {
	img := image.NewRGBA(image.Rect(0, 0, artworkEdgePx, artworkEdgePx))
	for y := 0; y < artworkEdgePx; y++ {
		for x := 0; x < artworkEdgePx; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
