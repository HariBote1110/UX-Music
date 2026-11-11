package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/store"

	"github.com/google/uuid"
)

const syncManagedLibraryDirName = "SyncLibrary"
const syncTransferProgressEventName = "ux-sync-transfer-progress"
const syncTransferEncodingOriginal = "original"
const syncTransferEncodingMP3320 = "mp3_320"
const syncTransferDirectionPull = "pull"
const syncTransferStageDownloading = "downloading"
const syncTransferStageDone = "done"
const syncTranscodeMP3320Capability = "library.transcode.mp3-320.v1"

var syncTransferProgressSink = emitSyncTransferProgress

type SyncPullResult struct {
	RemoteDeviceID    string   `json:"remoteDeviceId"`
	RemoteDisplayName string   `json:"remoteDisplayName"`
	Downloaded        int      `json:"downloaded"`
	Skipped           int      `json:"skipped"`
	Failed            int      `json:"failed"`
	ImportedPaths     []string `json:"importedPaths"`
	Errors            []string `json:"errors,omitempty"`
}

type SyncTransferProgress struct {
	Direction      string  `json:"direction"`
	Stage          string  `json:"stage"`
	TrackID        string  `json:"trackId,omitempty"`
	Title          string  `json:"title,omitempty"`
	FileName       string  `json:"fileName,omitempty"`
	Current        int     `json:"current"`
	Total          int     `json:"total"`
	BytesDone      int64   `json:"bytesDone"`
	BytesTotal     int64   `json:"bytesTotal"`
	BytesPerSecond float64 `json:"bytesPerSecond"`
	EncodingMode   string  `json:"encodingMode"`
	UpdatedAt      string  `json:"updatedAt"`
}

func downloadSyncTrackAsset(ctx context.Context, app *App, baseURL, token string, identity syncIdentityResponse, track map[string]interface{}, current, total int) (string, error) {
	trackID := syncTrackID(track)
	encodingMode := syncPreferredFormatForIdentity(identity)
	endpoint := baseURL + "/v1/sync/assets/" + url.PathEscape(trackID) + "/file"
	if encodingMode == syncTransferEncodingMP3320 {
		endpoint += "?encoding=mp3_320"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := syncAssetHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("sync asset request failed: %s", resp.Status)
	}
	responseEncoding := syncResponseTransferEncoding(resp)
	fileName := syncResponseFileName(resp, track)
	if encodingMode == syncTransferEncodingMP3320 && responseEncoding == syncTransferEncodingMP3320 {
		fileName = syncMP3TransferFileName(fileName)
	}
	destPath := syncManagedTrackDestination(identity, track, fileName)
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", err
	}
	tmpPath := destPath + ".tmp"
	out, err := os.Create(tmpPath)
	if err != nil {
		return "", err
	}
	progress := newSyncProgressReader(resp.Body, resp.ContentLength, func(done, totalBytes int64, bytesPerSecond float64) {
		app.emitSyncTransferProgress(SyncTransferProgress{
			Direction:      syncTransferDirectionPull,
			Stage:          syncTransferStageDownloading,
			TrackID:        trackID,
			Title:          syncTrackString(track, "title"),
			FileName:       filepath.Base(destPath),
			Current:        current,
			Total:          total,
			BytesDone:      done,
			BytesTotal:     totalBytes,
			BytesPerSecond: bytesPerSecond,
			EncodingMode:   responseEncoding,
		})
	})
	_, copyErr := io.Copy(out, progress)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", closeErr
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	importTrack := cloneSyncTrackMap(track)
	if responseEncoding == syncTransferEncodingMP3320 {
		importTrack["fileType"] = ".mp3"
		importTrack["syncTransferEncoding"] = syncTransferEncodingMP3320
		importTrack["audioBitrateKbps"] = 320
	}
	if artwork, err := downloadSyncArtworkAsset(ctx, baseURL, token, identity.DeviceID, trackID); err == nil && len(artwork) > 0 {
		importTrack["artwork"] = artwork
	}
	if err := upsertSyncImportedTrack(identity, importTrack, destPath); err != nil {
		return "", err
	}
	if err := applySyncImportedPlayCount(importTrack, destPath); err != nil {
		return "", err
	}
	app.emitSyncTransferProgress(SyncTransferProgress{
		Direction:    syncTransferDirectionPull,
		Stage:        syncTransferStageDone,
		TrackID:      trackID,
		Title:        syncTrackString(track, "title"),
		FileName:     filepath.Base(destPath),
		Current:      current,
		Total:        total,
		EncodingMode: responseEncoding,
	})
	return destPath, nil
}

func openSyncMP3Stream(ctx context.Context, inputPath string) (io.ReadCloser, func() error, error) {
	ffmpegPath, err := locateFfmpeg()
	if err != nil {
		return nil, nil, fmt.Errorf("ffmpeg not found: %w", err)
	}
	cmd := exec.CommandContext(ctx, ffmpegPath, "-i", inputPath, "-vn", "-codec:a", "libmp3lame", "-b:a", "320k", "-f", "mp3", "pipe:1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	wait := func() error {
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("ffmpeg mp3 stream failed: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	return stdout, wait, nil
}

type syncProgressReader struct {
	reader    io.Reader
	total     int64
	done      int64
	startedAt time.Time
	onRead    func(done, total int64, bytesPerSecond float64)
}

func newSyncProgressReader(reader io.Reader, total int64, onRead func(done, total int64, bytesPerSecond float64)) *syncProgressReader {
	return &syncProgressReader{
		reader:    reader,
		total:     total,
		startedAt: time.Now(),
		onRead:    onRead,
	}
}

func (r *syncProgressReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.done += int64(n)
		elapsed := time.Since(r.startedAt).Seconds()
		bytesPerSecond := float64(r.done)
		if elapsed > 0 {
			bytesPerSecond = float64(r.done) / elapsed
		}
		if r.onRead != nil {
			r.onRead(r.done, r.total, bytesPerSecond)
		}
	}
	return n, err
}

func (a *App) emitSyncTransferProgress(progress SyncTransferProgress) {
	progress.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	syncTransferProgressSink(appContext(a), progress)
}

func emitSyncTransferProgress(ctx context.Context, progress SyncTransferProgress) {
	if ctx != nil {
		eventsEmitFunc(ctx, syncTransferProgressEventName, progress)
	}
}

func appContext(a *App) context.Context {
	if a == nil {
		return nil
	}
	return a.ctx
}

func normaliseSyncTransferEncodingMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case syncTransferEncodingMP3320:
		return syncTransferEncodingMP3320
	default:
		return syncTransferEncodingOriginal
	}
}

func syncPreferredFormat() string {
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		return syncTransferEncodingOriginal
	}
	return normaliseSyncTransferEncodingMode(syncCatalogString(settings, syncPreferredFormatSettingsKey))
}

func syncPreferredFormatForIdentity(identity syncIdentityResponse) string {
	preferred := syncPreferredFormat()
	if preferred != syncTransferEncodingMP3320 {
		return syncTransferEncodingOriginal
	}
	if !syncIdentityHasCapability(identity, syncTranscodeMP3320Capability) {
		return syncTransferEncodingOriginal
	}
	return syncTransferEncodingMP3320
}

func syncIdentityHasCapability(identity syncIdentityResponse, capability string) bool {
	for _, item := range identity.Capabilities {
		if strings.TrimSpace(item) == capability {
			return true
		}
	}
	return false
}

func syncResponseTransferEncoding(resp *http.Response) string {
	if resp == nil {
		return syncTransferEncodingOriginal
	}
	return normaliseSyncTransferEncodingMode(resp.Header.Get("X-UX-Music-Sync-Transfer-Encoding"))
}

func syncMP3TransferFileName(path string) string {
	base := filepath.Base(path)
	if base == "" || base == "." {
		return "track.mp3"
	}
	ext := filepath.Ext(base)
	if ext == "" {
		return base + ".mp3"
	}
	return strings.TrimSuffix(base, ext) + ".mp3"
}

func cloneSyncTrackMap(track map[string]interface{}) map[string]interface{} {
	clone := make(map[string]interface{}, len(track))
	for key, value := range track {
		clone[key] = value
	}
	return clone
}

func syncAssetHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Minute}
}

func syncManagedTrackDestination(identity syncIdentityResponse, track map[string]interface{}, fileName string) string {
	if strings.TrimSpace(fileName) == "" || fileName == "." {
		fileName = syncTrackID(track)
	}
	if ext := strings.TrimSpace(syncTrackString(track, "fileType")); ext != "" && filepath.Ext(fileName) == "" {
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		fileName += ext
	}
	deviceDir := sanitiseFileName(firstNonEmpty(identity.DisplayName, identity.DeviceID, "Remote Device"))
	artistDir := sanitiseFileName(firstNonEmpty(syncTrackString(track, "albumartist"), syncTrackString(track, "artist"), "Unknown Artist"))
	albumDir := sanitiseFileName(firstNonEmpty(syncTrackString(track, "album"), "Unknown Album"))
	return filepath.Join(config.GetUserDataPath(), syncManagedLibraryDirName, deviceDir, artistDir, albumDir, sanitiseFileName(fileName))
}

func syncResponseFileName(resp *http.Response, track map[string]interface{}) string {
	if resp != nil {
		if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
			if filename := strings.TrimSpace(params["filename"]); filename != "" {
				return filepath.Base(filename)
			}
		}
	}
	if path := syncTrackString(track, "path"); path != "" {
		return filepath.Base(path)
	}
	return syncTrackID(track)
}

func upsertSyncImportedTrack(identity syncIdentityResponse, track map[string]interface{}, destPath string) error {
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return err
	}
	trackID := syncTrackID(track)
	now := time.Now().UTC().Format(time.RFC3339)
	next := make(map[string]interface{}, len(track)+6)
	for key, value := range track {
		if key == "artwork" || key == "syncPlayCount" {
			continue
		}
		next[key] = value
	}
	if artwork := sanitiseSyncArtworkValue(track["artwork"]); len(artwork) > 0 {
		next["artwork"] = artwork
	}
	next["id"] = uuid.NewString()
	next["path"] = destPath
	next["syncSourceDeviceId"] = identity.DeviceID
	next["syncSourceTrackId"] = trackID
	next["syncImportedAt"] = now
	if info, err := os.Stat(destPath); err == nil {
		next["fileSize"] = info.Size()
	}
	for i, item := range library {
		existing, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if existing["syncSourceDeviceId"] == identity.DeviceID && existing["syncSourceTrackId"] == trackID {
			if id, _ := existing["id"].(string); strings.TrimSpace(id) != "" {
				next["id"] = id
			}
			library[i] = next
			return store.Instance.Save("library", library)
		}
	}
	library = append(library, next)
	return store.Instance.Save("library", library)
}

var errSyncArtworkNotFound = fmt.Errorf("sync artwork not found")

func downloadSyncArtworkAsset(ctx context.Context, baseURL, token, deviceID, trackID string) (map[string]string, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/sync/assets/" + url.PathEscape(trackID) + "/artwork"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := syncAssetHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errSyncArtworkNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sync artwork request failed: %s", resp.Status)
	}
	return saveSyncArtworkAsset(deviceID, trackID, syncResponseFileName(resp, map[string]interface{}{"id": trackID}), resp.Body)
}

func saveSyncArtworkAsset(deviceID, trackID, fileName string, artwork io.Reader) (map[string]string, error) {
	destPath := syncArtworkDestination(deviceID, trackID, fileName)
	thumbnailPath := syncArtworkThumbnailDestination(destPath)
	data, err := io.ReadAll(artwork)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	if err := writeSyncArtworkFile(destPath, data); err != nil {
		return nil, err
	}
	if err := writeSyncArtworkFile(thumbnailPath, data); err != nil {
		return nil, err
	}
	return map[string]string{
		"full":      filepath.Base(destPath),
		"thumbnail": filepath.Base(thumbnailPath),
	}, nil
}

func syncArtworkDestination(deviceID, trackID, fileName string) string {
	ext := strings.ToLower(filepath.Ext(fileName))
	switch ext {
	case ".webp", ".jpg", ".jpeg", ".png":
	default:
		ext = ".webp"
	}
	name := sanitiseFileName(firstNonEmpty(deviceID, "device") + "-" + firstNonEmpty(trackID, "track") + ext)
	return filepath.Join(config.GetUserDataPath(), "Artworks", name)
}

func syncArtworkThumbnailDestination(fullPath string) string {
	base := filepath.Base(fullPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".webp"
	}
	return filepath.Join(filepath.Dir(fullPath), "thumbnails", stem+"_thumb"+ext)
}

func writeSyncArtworkFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func sanitiseSyncArtworkValue(raw interface{}) map[string]string {
	source, ok := raw.(map[string]interface{})
	if !ok {
		if typed, ok := raw.(map[string]string); ok {
			source = make(map[string]interface{}, len(typed))
			for key, value := range typed {
				source[key] = value
			}
		}
	}
	if source == nil {
		return nil
	}
	clean := map[string]string{}
	for _, key := range []string{"full", "thumbnail"} {
		value, _ := source[key].(string)
		name := sanitiseSyncArtworkFileName(value)
		if name != "" {
			clean[key] = name
		}
	}
	return clean
}

func sanitiseSyncArtworkFileName(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, `\`, `/`))
	if raw == "" || strings.Contains(raw, "/") {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(raw))
	switch ext {
	case ".webp", ".jpg", ".jpeg", ".png":
		return filepath.Base(raw)
	default:
		return ""
	}
}

func syncImportedTrackPath(deviceID, trackID string) string {
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return ""
	}
	for _, item := range library {
		existing, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if existing["syncSourceDeviceId"] == deviceID && existing["syncSourceTrackId"] == trackID {
			if path, _ := existing["path"].(string); strings.TrimSpace(path) != "" {
				if _, err := os.Stat(path); err == nil {
					return path
				}
			}
		}
	}
	return ""
}

func syncTrackID(track map[string]interface{}) string {
	return firstNonEmpty(syncTrackString(track, "id"), syncTrackString(track, "trackId"))
}

func syncTrackString(track map[string]interface{}, key string) string {
	if track == nil {
		return ""
	}
	switch value := track[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case fmt.Stringer:
		return strings.TrimSpace(value.String())
	case float64:
		return strconv.FormatInt(int64(value), 10)
	case int:
		return strconv.Itoa(value)
	default:
		return ""
	}
}

func normaliseSyncPlayCountForTransfer(raw interface{}) map[string]interface{} {
	entry, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	count := syncSettingFloat64(entry["count"])
	if count <= 0 {
		return nil
	}
	clean := map[string]interface{}{"count": count}
	if history, ok := entry["history"].([]interface{}); ok && len(history) > 0 {
		clean["history"] = append([]interface{}{}, history...)
	}
	return clean
}

func applySyncImportedPlayCount(track map[string]interface{}, destPath string) error {
	if strings.TrimSpace(destPath) == "" {
		return nil
	}
	playCount := normaliseSyncPlayCountForTransfer(track["syncPlayCount"])
	if len(playCount) == 0 {
		return nil
	}
	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		counts = map[string]interface{}{}
	}
	entry := normalisePlayCountEntry(counts[destPath])
	incomingCount := syncSettingFloat64(playCount["count"])
	currentCount := syncSettingFloat64(entry["count"])
	if incomingCount >= currentCount {
		entry["count"] = incomingCount
		if history, ok := playCount["history"].([]interface{}); ok {
			entry["history"] = trimPlayCountHistory(history)
		}
	}
	counts[destPath] = entry
	if err := store.Instance.Save("playcounts", counts); err != nil {
		return err
	}
	return applySyncImportedPlayCountBase(playCount, destPath)
}

func applySyncImportedPlayCountBase(playCount map[string]interface{}, destPath string) error {
	migration, err := store.Instance.LoadMap(syncPlayCountBaseMigrationStoreName)
	if err != nil {
		return nil
	}
	if migrated, _ := migration["migrated"].(bool); !migrated {
		return nil
	}
	base, err := store.Instance.LoadMap(syncPlayCountBaseStoreName)
	if err != nil {
		base = map[string]interface{}{}
	}
	entry := normalisePlayCountEntry(base[destPath])
	incomingCount := syncSettingFloat64(playCount["count"])
	targetBaseCount := incomingCount - float64(syncLocalProjectedPlayCount(destPath))
	if targetBaseCount < 0 {
		targetBaseCount = 0
	}
	currentCount := syncSettingFloat64(entry["count"])
	if targetBaseCount != currentCount {
		entry["count"] = targetBaseCount
	}
	if history, ok := playCount["history"].([]interface{}); ok && len(history) > 0 {
		entry["history"] = trimPlayCountHistory(history)
	}
	base[destPath] = entry
	if err := store.Instance.Save(syncPlayCountBaseStoreName, base); err != nil {
		return err
	}
	return recalculateAllSyncPlayCounts()
}

func syncLocalProjectedPlayCount(path string) int {
	events, err := loadSyncPlayEvents()
	if err != nil {
		return 0
	}
	if playCount, ok := syncPlayCountsByResolvedPath(events)[path]; ok {
		return playCount.Count
	}
	return 0
}

func loadSyncAuthTokenForDevice(deviceID string) (string, error) {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return "", fmt.Errorf("missing sync device id")
	}
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		return "", err
	}
	rawTokens, _ := settings[deviceAuthTokensSettingsKey].(map[string]interface{})
	token, _ := rawTokens[deviceID].(string)
	token = strings.TrimSpace(token)
	if token == "" {
		return "", fmt.Errorf("sync peer is not paired: %s", deviceID)
	}
	return token, nil
}
