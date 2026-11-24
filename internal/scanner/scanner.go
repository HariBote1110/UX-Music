package scanner

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dhowden/tag"
)

// Song represents the metadata of a music file
type Song struct {
	ID          string      `json:"id"`
	Path        string      `json:"path"`
	Title       string      `json:"title"`
	Artist      string      `json:"artist"`
	Album       string      `json:"album"`
	AlbumArtist string      `json:"albumartist"`
	Year        int         `json:"year"`
	Genre       string      `json:"genre"`
	Duration    float64     `json:"duration"`
	Composer    string      `json:"composer"`
	TrackTotal  int         `json:"trackTotal"`
	DiscTotal   int         `json:"discTotal"`
	TrackNumber int         `json:"trackNumber"`
	DiscNumber  int         `json:"discNumber"`
	FileSize    int64       `json:"fileSize"`
	FileType    string      `json:"fileType"`
	SampleRate  int         `json:"sampleRate,omitempty"`
	BitDepth    int         `json:"bitDepth,omitempty"`
	Artwork     interface{} `json:"artwork,omitempty"`
	// ArtworkHash is the SHA-256 of the first embedded cover that decodes. It is not
	// serialised; the library scan reads the bytes back only when it stores them.
	ArtworkHash string `json:"-"`
}

var supportedExtensions = map[string]bool{
	".opus": true,
	".mp3":  true,
	".flac": true,
	".wav":  true,
	".ogg":  true,
	".m4a":  true,
	".mp4":  true,
}

// ScanResult holds the result of a scan operation
type ScanResult struct {
	Songs []Song `json:"songs"`
	Count int    `json:"count"`
	Time  int64  `json:"timeMs"`
}

// ScanLibrary scans the given directories for music files
func ScanLibrary(paths []string, artworksDir string) ScanResult {
	start := time.Now()
	var wg sync.WaitGroup
	songsChan := make(chan Song, 100)

	for _, rootPath := range paths {
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			walkDirectory(p, &wg, songsChan, artworksDir)
		}(rootPath)
	}

	go func() {
		wg.Wait()
		close(songsChan)
	}()

	var songs []Song
	for song := range songsChan {
		songs = append(songs, song)
	}

	elapsed := time.Since(start).Milliseconds()
	return ScanResult{
		Songs: songs,
		Count: len(songs),
		Time:  elapsed,
	}
}

func walkDirectory(root string, wg *sync.WaitGroup, songsChan chan<- Song, artworksDir string) {
	workers := runtime.NumCPU()
	if workers < 4 {
		workers = 4
	}
	if workers > 32 {
		workers = 32
	}
	sem := make(chan struct{}, workers)

	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".ux-metadata-") {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if supportedExtensions[ext] {
			wg.Add(1)
			sem <- struct{}{}
			go func(filePath string, info os.FileInfo) {
				defer wg.Done()
				defer func() { <-sem }()
				song := parseFile(filePath, info, artworksDir)
				songsChan <- song
			}(path, nil)
		}
		return nil
	})
}

func parseFile(path string, info os.FileInfo, artworksDir string) Song {
	f, err := os.Open(path)
	if err != nil {
		return Song{ID: path, Path: path, Title: filepath.Base(path)}
	}
	defer f.Close()

	fileInfo, _ := f.Stat()
	size := int64(0)
	if fileInfo != nil {
		size = fileInfo.Size()
	}

	fileType := strings.ToLower(filepath.Ext(path))
	song := Song{
		ID:       path,
		Path:     path,
		FileSize: size,
		FileType: fileType,
	}

	m, err := tag.ReadFrom(f)
	if err == nil {
		song.Title = m.Title()
		song.Artist = m.Artist()
		song.Album = m.Album()
		song.AlbumArtist = m.AlbumArtist()
		song.Year = m.Year()
		song.Genre = m.Genre()
		song.Composer = ReadComposer(m)
		song.TrackNumber, song.TrackTotal = m.Track()
		song.DiscNumber, song.DiscTotal = m.Disc()
		song.ArtworkHash = coverHash(coverData(m))
	}

	// Duration, SampleRate and BitDepth come only from the probe (the tag
	// library does not provide them), so a file whose tags are otherwise
	// complete must still be probed or it is indexed with Duration=0.
	needsProbe := fileType == ".m4a" || fileType == ".mp4" ||
		song.Title == "" || song.Artist == "" || song.Album == "" || song.TrackNumber == 0 || song.DiscNumber == 0 ||
		song.Duration == 0
	if needsProbe {
		if probe, probeErr := readMetadataWithFFprobe(path); probeErr == nil {
			if song.Title == "" && probe.Title != "" {
				song.Title = probe.Title
			}
			if song.Artist == "" && probe.Artist != "" {
				song.Artist = probe.Artist
			}
			if song.Album == "" && probe.Album != "" {
				song.Album = probe.Album
			}
			if song.AlbumArtist == "" && probe.AlbumArtist != "" {
				song.AlbumArtist = probe.AlbumArtist
			}
			if song.Year == 0 && probe.Year > 0 {
				song.Year = probe.Year
			}
			if song.Genre == "" && probe.Genre != "" {
				song.Genre = probe.Genre
			}
			if song.TrackNumber == 0 && probe.TrackNumber > 0 {
				song.TrackNumber = probe.TrackNumber
			}
			if song.DiscNumber == 0 && probe.DiscNumber > 0 {
				song.DiscNumber = probe.DiscNumber
			}
			if song.Duration == 0 && probe.Duration > 0 {
				song.Duration = probe.Duration
			}
			if song.SampleRate == 0 && probe.SampleRate > 0 {
				song.SampleRate = probe.SampleRate
			}
			if song.BitDepth == 0 && probe.BitDepth > 0 {
				song.BitDepth = probe.BitDepth
			}
		}
	}

	if song.Title == "" {
		song.Title = filepath.Base(path)
	}
	if song.Artist == "" {
		song.Artist = "Unknown Artist"
	}
	if song.Album == "" {
		song.Album = "Unknown Album"
	}

	if artworksDir != "" {
		if artwork, err := extractAndSaveArtwork(path, artworksDir); err == nil {
			song.Artwork = artwork
		}
	}

	return song
}

// ReadComposer avoids the Vorbis reader's performer/artist fallback.
func ReadComposer(m tag.Metadata) string {
	if m.Format() == tag.VORBIS {
		value, _ := m.Raw()["composer"].(string)
		return value
	}
	return m.Composer()
}
