package cdrip

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ripper manages CD ripping operations
type Ripper struct {
	CDParanoiaPath string
	FFmpegPath     string
	UserDataPath   string
	// RunCommand may be supplied before use to replace external processes.
	RunCommand func(context.Context, string, ...string) ([]byte, error)
	mu         sync.Mutex
	cancel     context.CancelFunc
	openDisc   func() (DiscReader, error)
}

var resolvedBinaryPaths sync.Map

// ErrNoDisc identifies a scan that could not find an audio CD.
var ErrNoDisc = errors.New("CD が見つかりません。ディスクを入れてから再読込してください。")

// ErrDriveBusy identifies a scan whose device is in use by another application.
var ErrDriveBusy = errors.New("CD を読み込めません。ほかのアプリ（ミュージックなど）が CD を使っていないか確認してから再読込してください。")

// NewRipper creates a new Ripper instance
func NewRipper(cdParanoiaPath, ffmpegPath, userDataPath string) *Ripper {
	ripper := &Ripper{
		CDParanoiaPath: cdParanoiaPath,
		FFmpegPath:     ffmpegPath,
		UserDataPath:   userDataPath,
	}
	if nativeReaderEnabled() {
		ripper.openDisc = func() (DiscReader, error) { return nativeDiscFactory() }
	}
	return ripper
}

func isExecutable(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return false
	}
	info, err := os.Stat(trimmed)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func resolveBinaryPath(name, explicitPath string) (string, error) {
	if cached, ok := resolvedBinaryPaths.Load(name); ok {
		if path, ok := cached.(string); ok && isExecutable(path) {
			return path, nil
		}
		resolvedBinaryPaths.Delete(name)
	}

	if isExecutable(explicitPath) {
		resolvedBinaryPaths.Store(name, explicitPath)
		return explicitPath, nil
	}

	if path, err := exec.LookPath(name); err == nil && isExecutable(path) {
		resolvedBinaryPaths.Store(name, path)
		return path, nil
	}

	binaryName := name
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		binaryName = name + ".exe"
	}

	var candidates []string
	if execPath, err := os.Executable(); err == nil {
		execDir := filepath.Dir(execPath)
		candidates = append(candidates,
			// production: UX-Music.app/Contents/Resources/bin/
			filepath.Clean(filepath.Join(execDir, "..", "Resources", "bin", binaryName)),
			filepath.Clean(filepath.Join(execDir, "..", "Resources", binaryName)),
			// wails dev: project root bin/macos/
			filepath.Clean(filepath.Join(execDir, "bin", "macos", binaryName)),
			filepath.Clean(filepath.Join(execDir, "..", "bin", "macos", binaryName)),
			filepath.Clean(filepath.Join(execDir, "..", "..", "bin", "macos", binaryName)),
		)
	}
	candidates = append(candidates,
		filepath.Join("/opt/homebrew/bin", binaryName),
		filepath.Join("/usr/local/bin", binaryName),
		filepath.Join("/opt/local/bin", binaryName),
		filepath.Join("/usr/bin", binaryName),
		filepath.Join("/bin", binaryName),
	)

	for _, candidate := range candidates {
		if isExecutable(candidate) {
			resolvedBinaryPaths.Store(name, candidate)
			fmt.Printf("[CDRip] binary resolved: %s -> %s\n", name, candidate)
			return candidate, nil
		}
	}

	return "", fmt.Errorf("%s が見つかりません (PATH=%q)", name, os.Getenv("PATH"))
}

// resolveCDParanoiaPath は cdparanoia を解決し、見つからない場合は
// libcdio-paranoia が提供する cd-paranoia（ハイフンあり）へフォールバックする。
func resolveCDParanoiaPath(explicitPath string) (string, error) {
	if path, err := resolveBinaryPath("cdparanoia", explicitPath); err == nil {
		return path, nil
	}
	// Homebrew の libcdio-paranoia は "cd-paranoia" というバイナリ名で提供される
	if path, err := resolveBinaryPath("cd-paranoia", ""); err == nil {
		fmt.Println("[CDRip] cdparanoia not found — falling back to cd-paranoia (libcdio-paranoia)")
		return path, nil
	}
	return "", fmt.Errorf("cdparanoia または cd-paranoia が見つかりません。`brew install libcdio-paranoia` でインストールしてください")
}

// OutputDir returns the directory where ripped files are saved.
func (r *Ripper) OutputDir(libraryPath string) string {
	return filepath.Join(libraryPath, "CD Rips")
}

// GetTrackList scans the CD for tracks
func (r *Ripper) GetTrackList() ([]Track, error) {
	if r.openDisc != nil {
		reader, err := r.openDisc()
		if err == nil {
			defer reader.Close()
			toc, err := reader.ReadTOC()
			if err != nil {
				return nil, fmt.Errorf("failed to read disc TOC: %w", err)
			}
			return tracksFromTOC(toc), nil
		}
		fmt.Printf("[CDRip] native reader unavailable; falling back to cdparanoia: %v\n", err)
	}

	output, err := r.run(context.Background(), "cdparanoia", "-Q")
	if err != nil {
		wording := strings.ToLower(string(output))
		if strings.Contains(wording, "resource busy") {
			return nil, ErrDriveBusy
		}
		for _, phrase := range []string{"no disc", "no medium", "no cdrom", "no cd-rom", "unable to open disc", "unable to find an audio cd", "unable to open cdrom drive", "could not find any cd-rom drive", "no audio cd", "no drive", "no cd/dvd/bd media", "unable find or access a cd-rom drive", "unable to find or access a cd-rom drive"} {
			if strings.Contains(wording, phrase) {
				return nil, ErrNoDisc
			}
		}
		return nil, fmt.Errorf("CD の読み込みに失敗しました: %w: %s", err, output)
	}
	return parseTrackList(string(output)), nil
}

func parseTrackList(output string) []Track {
	var tracks []Track
	scanner := bufio.NewScanner(strings.NewReader(output))
	// Regex matches lines like: "  1. 12345" where 1 is track number, 12345 is sectors
	re := regexp.MustCompile(`^\s*(\d+)\.\s+(\d+)`)

	for scanner.Scan() {
		line := scanner.Text()
		matches := re.FindStringSubmatch(line)
		if len(matches) == 3 {
			num, _ := strconv.Atoi(matches[1])
			sectors, _ := strconv.Atoi(matches[2])
			tracks = append(tracks, Track{
				Number:  num,
				Title:   fmt.Sprintf("Track %d", num),
				Artist:  "Unknown Artist",
				Sectors: sectors,
			})
		}
	}
	return tracks
}

// StartRip rips selected tracks and returns the output file paths.
// progressChan is used to report progress. It can be nil.
// Completed paths are returned even on failure; the error reports
// cancellation or the tracks that could not be ripped, so a caller can
// distinguish a full success from a partial or cancelled rip.
func (r *Ripper) StartRip(tracks []Track, options RipOptions, libraryPath string, progressChan chan<- RipProgress) ([]string, error) {
	ctx, finish, err := r.BeginRip()
	if err != nil {
		return nil, err
	}
	defer finish()
	result := r.RipContext(ctx, tracks, options, libraryPath, progressChan)
	if result.Cancelled {
		return result.Paths, context.Canceled
	}
	if len(result.Failed) > 0 {
		numbers := make([]string, 0, len(result.Failed))
		for _, f := range result.Failed {
			numbers = append(numbers, strconv.Itoa(f.TrackNumber))
		}
		return result.Paths, fmt.Errorf("CD の取り込みに失敗したトラックがあります: %s", strings.Join(numbers, ", "))
	}
	return result.Paths, nil
}

// BeginRip reserves the drive until the returned release function is called.
// Callers importing completed files should retain the reservation during import.
func (r *Ripper) BeginRip() (context.Context, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return nil, nil, errors.New("取り込み中です。")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			cancel()
			r.cancel = nil
		})
	}, nil
}

// CancelRip interrupts the current operation, if any.
func (r *Ripper) CancelRip() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
}

// Eject releases the disc only when no rip is reserved.
func (r *Ripper) Eject() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return errors.New("取り込み中は取り出せません。")
	}
	output, err := r.run(context.Background(), "drutil", "eject")
	if err != nil {
		return fmt.Errorf("CD を取り出せませんでした: %w: %s", err, output)
	}
	return nil
}

func (r *Ripper) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if r.RunCommand != nil {
		return r.RunCommand(ctx, name, args...)
	}
	var path string
	var err error
	switch name {
	case "cdparanoia":
		path, err = resolveCDParanoiaPath(r.CDParanoiaPath)
	case "ffmpeg":
		path, err = resolveBinaryPath(name, r.FFmpegPath)
	default:
		path, err = exec.LookPath(name)
	}
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, path, args...).CombinedOutput()
}

// RipContext processes every selected track and preserves successful results.
// The caller must reserve the drive with BeginRip.
func (r *Ripper) RipContext(ctx context.Context, tracks []Track, options RipOptions, libraryPath string, progressChan chan<- RipProgress) RipResult {
	result := RipResult{Paths: []string{}, Failed: []RipFailure{}}
	outputDir := r.OutputDir(libraryPath)
	artworkPath, cleanup, err := r.prepareArtwork(ctx, options)
	defer cleanup()
	if err != nil {
		result.ArtworkWarning = "アートワークを使用できませんでした: " + err.Error()
	}
	var reader DiscReader
	if r.openDisc != nil && ctx.Err() == nil {
		reader, err = r.openDisc()
		if err != nil {
			fmt.Printf("[CDRip] native reader unavailable: %v\n", err)
			reader = nil
		} else {
			defer reader.Close()
		}
	}
	for _, track := range tracks {
		if ctx.Err() != nil {
			result.Cancelled = true
			break
		}
		if progressChan != nil {
			progressChan <- RipProgress{TrackNumber: track.Number, Status: "ripping"}
		}
		path, err := r.ripAndConvert(ctx, track, outputDir, options, artworkPath, progressChan, reader)
		if err != nil {
			if ctx.Err() != nil {
				result.Cancelled = true
				if progressChan != nil {
					progressChan <- RipProgress{TrackNumber: track.Number, Status: "cancelled"}
				}
				break
			}
			result.Failed = append(result.Failed, RipFailure{TrackNumber: track.Number, Title: track.Title, Error: err.Error()})
			if progressChan != nil {
				progressChan <- RipProgress{TrackNumber: track.Number, Status: "error", Error: err.Error()}
			}
			continue
		}
		result.Paths = append(result.Paths, path)
		if progressChan != nil {
			progressChan <- RipProgress{TrackNumber: track.Number, Status: "completed", Percent: 100}
		}
	}
	if ctx.Err() != nil {
		result.Cancelled = true
	}
	return result
}

func (r *Ripper) ripAndConvert(ctx context.Context, track Track, outputDir string, options RipOptions, artworkPath string, progressChan chan<- RipProgress, reader DiscReader) (string, error) {
	safeTitle := sanitize(track.Title)
	artist := track.AlbumArtist
	if strings.TrimSpace(artist) == "" {
		artist = track.Artist
	}
	if strings.TrimSpace(artist) == "" {
		artist = "Unknown Artist"
	}
	safeArtist := sanitize(artist)
	album := track.Album
	if strings.TrimSpace(album) == "" {
		album = "Unknown Album"
	}

	tempWav := filepath.Join(r.UserDataPath, fmt.Sprintf("rip_%d_track%d.wav", time.Now().UnixNano(), track.Number))

	defer os.Remove(tempWav)
	artistDir := filepath.Join(outputDir, safeArtist, sanitize(album))
	if err := os.MkdirAll(artistDir, 0755); err != nil {
		return "", err
	}

	// Extension map
	ext := "m4a"
	switch options.Format {
	case "flac":
		ext = "flac"
	case "wav":
		ext = "wav"
	case "mp3":
		ext = "mp3"
	}

	filename := fmt.Sprintf("%02d - %s.%s", track.Number, safeTitle, ext)
	finalPath := filepath.Join(artistDir, filename)
	partial, err := os.CreateTemp(artistDir, ".rip-*."+ext)
	if err != nil {
		return "", err
	}
	partialPath := partial.Name()
	if err = partial.Close(); err != nil {
		os.Remove(partialPath)
		return "", err
	}
	defer os.Remove(partialPath)

	// 1. Rip to WAV
	if reader != nil {
		fmt.Printf("[Ripper] Running native Go reader for track %d (mode: %s)\n", track.Number, options.Mode)
		err := WritePCM16LEStream(tempWav, int64(track.Sectors*CDSectorBytes), func(writer io.Writer) error {
			_, err := SecureReadTrackTo(contextWriter{ctx: ctx, writer: writer}, reader, track.Number, SecureReadOptions{
				Mode: options.Mode,
				Progress: func(sectorsRead int) {
					if progressChan != nil && track.Sectors > 0 {
						progressChan <- RipProgress{TrackNumber: track.Number, Status: "ripping", Percent: float64(sectorsRead) / float64(track.Sectors) * 95}
					}
				},
			})
			return err
		})
		if err != nil {
			return "", err
		}
	} else {
		fmt.Printf("[Ripper] Running cdparanoia for track %d (mode: %s)\n", track.Number, options.Mode)
		cdArgs := []string{"-w"}
		if options.Mode == "burst" {
			cdArgs = append(cdArgs, "-Z")
		}
		cdArgs = append(cdArgs, strconv.Itoa(track.Number), tempWav)
		// Monitor the growing WAV while cdparanoia is running so the UI retains
		// the same ripping progress semantics as the native reader.
		expectedBytes := int64(track.Sectors)*CDSectorBytes + 44
		ripDone := make(chan struct{})
		var progressWg sync.WaitGroup
		if progressChan != nil && expectedBytes > 44 {
			progressWg.Add(1)
			go func() {
				defer progressWg.Done()
				ticker := time.NewTicker(400 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-ripDone:
						return
					case <-ticker.C:
						info, err := os.Stat(tempWav)
						if err != nil {
							continue
						}
						pct := float64(info.Size()) / float64(expectedBytes) * 95
						if pct > 95 {
							pct = 95
						}
						progressChan <- RipProgress{TrackNumber: track.Number, Status: "ripping", Percent: pct}
					}
				}
			}()
		}
		ripOutput, ripErr := r.run(ctx, "cdparanoia", cdArgs...)
		close(ripDone)
		progressWg.Wait()
		if ripErr != nil {
			return "", fmt.Errorf("cdparanoia failed: %w. Output: %s", ripErr, string(ripOutput))
		}
	}
	if progressChan != nil {
		progressChan <- RipProgress{TrackNumber: track.Number, Status: "encoding", Percent: 95}
	}

	// 2. Encode
	fmt.Printf("[Ripper] Encoding track %d to %s\n", track.Number, finalPath)
	var args []string
	args = append(args, "-i", tempWav)

	// Artwork input (must come before output options)
	hasArtwork := artworkPath != "" && options.Format != "wav"
	if hasArtwork {
		args = append(args, "-i", artworkPath)
	}

	// Stream mapping
	if hasArtwork {
		args = append(args, "-map", "0:a", "-map", "1:0")
	}

	// Codec configuration
	switch options.Format {
	case "flac":
		args = append(args, "-c:a", "flac")
	case "alac":
		args = append(args, "-c:a", "alac")
	case "wav":
		args = append(args, "-c:a", "pcm_s16le")
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", options.Bitrate)
	case "aac":
		args = append(args, "-c:a", "aac", "-b:a", options.Bitrate)
	default:
		args = append(args, "-c:a", "aac", "-b:a", "320k") // default
	}

	if hasArtwork {
		args = append(args, "-c:v", "copy", "-disposition:v", "attached_pic")
	}

	// Metadata
	args = append(args,
		"-metadata", "title="+track.Title,
		"-metadata", "artist="+track.Artist,
		"-metadata", "album="+track.Album,
		"-metadata", fmt.Sprintf("track=%d", track.Number),
	)

	if track.Year > 0 {
		args = append(args, "-metadata", fmt.Sprintf("date=%d", track.Year))
	}
	if track.AlbumArtist != "" {
		args = append(args, "-metadata", "album_artist="+track.AlbumArtist)
	}
	args = append(args, "-y", partialPath)

	if output, err := r.run(ctx, "ffmpeg", args...); err != nil {
		return "", fmt.Errorf("ffmpeg failed: %s: %w", string(output), err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(partialPath, finalPath); err != nil {
		return "", err
	}

	return finalPath, nil
}

const maxArtworkBytes = 20 * 1024 * 1024

type contextWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.writer.Write(p)
}

func (r *Ripper) prepareArtwork(ctx context.Context, options RipOptions) (string, func(), error) {
	if options.ArtworkData == "" && options.ArtworkPath == "" && options.ArtworkURL == "" {
		return "", func() {}, nil
	}
	file, err := os.CreateTemp(r.UserDataPath, "temp_artwork_*.jpg")
	if err != nil {
		return "", func() {}, err
	}
	path := file.Name()
	file.Close()
	cleanup := func() { os.Remove(path) }
	switch {
	case options.ArtworkData != "":
		err = saveDataURL(options.ArtworkData, path)
	case options.ArtworkPath != "":
		var source *os.File
		source, err = os.Open(options.ArtworkPath)
		if err == nil {
			defer source.Close()
			var info os.FileInfo
			info, err = source.Stat()
			if err == nil {
				if !info.Mode().IsRegular() || info.Size() > maxArtworkBytes {
					err = errors.New("アートワークには20 MB以下の通常ファイルを指定してください。")
				} else {
					err = saveArtwork(source, path)
				}
			}
		}
	default:
		err = downloadArtwork(ctx, options.ArtworkURL, path)
	}
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}

func saveDataURL(dataURL, dest string) error {
	comma := strings.Index(dataURL, ",")
	if comma < 0 || !strings.HasPrefix(dataURL, "data:image/") || !strings.HasSuffix(dataURL[:comma], ";base64") {
		return errors.New("画像データURLが不正です。")
	}
	encoded := dataURL[comma+1:]
	if len(encoded) > base64.StdEncoding.EncodedLen(maxArtworkBytes) {
		return errors.New("アートワークが20 MBを超えています。")
	}
	return saveArtwork(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), dest)
}

func saveArtwork(source io.Reader, dest string) error {
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(source, maxArtworkBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(dest)
		return copyErr
	}
	if n > maxArtworkBytes {
		os.Remove(dest)
		return errors.New("アートワークが20 MBを超えています。")
	}
	return closeErr
}

func downloadArtwork(ctx context.Context, url, dest string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("画像の取得に失敗しました（HTTP %d）。", resp.StatusCode)
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") {
		return errors.New("画像以外の応答を受信しました。")
	}
	if resp.ContentLength > maxArtworkBytes {
		return errors.New("アートワークが20 MBを超えています。")
	}
	return saveArtwork(resp.Body, dest)
}

func sanitize(name string) string {
	// Simple sanitization
	invalid := []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"}
	result := name
	for _, char := range invalid {
		result = strings.ReplaceAll(result, char, "_")
	}
	result = strings.TrimSpace(result)
	if result == "" || result == "." || result == ".." {
		return "_"
	}
	return result
}
