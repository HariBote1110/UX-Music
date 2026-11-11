package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"ux-music-sidecar/internal/store"
)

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
