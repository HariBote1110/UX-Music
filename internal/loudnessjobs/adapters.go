package loudnessjobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/pkg/normalize"
)

// FFmpegAdapter reuses normalize's executable resolution. volumedetect's
// max_volume is sample peak, never true peak. loudnorm supplies EBU R128 values.
// The encoder writes only the supplied staging path; the service owns replacement.
type FFmpegAdapter struct{ Normalizer *normalize.Normalizer }

func (a FFmpegAdapter) executable() (string, error) {
	if a.Normalizer == nil {
		return "", apicore.DependencyUnavailable()
	}
	p, e := a.Normalizer.FFmpegExecutable()
	if e != nil {
		return "", apicore.DependencyUnavailable()
	}
	return p, nil
}
func (a FFmpegAdapter) Measure(ctx context.Context, path string, metric api.LoudnessMeasurementMetric) (float64, error) {
	if metric == "meanDbfs" || metric == "samplePeakDbfs" {
		if a.Normalizer == nil {
			return 0, apicore.DependencyUnavailable()
		}
		v := a.Normalizer.AnalyzeLoudnessContext(ctx, path)
		if ctx.Err() != nil {
			return 0, publicError(ctx.Err())
		}
		if !v.Success {
			return 0, apicore.PreconditionFailed()
		}
		if metric == "meanDbfs" {
			return v.Loudness, nil
		}
		return v.TruePeak, nil
	}
	if metric != "integratedLufs" && metric != "truePeakDbtp" {
		return 0, apicore.InvalidRequest()
	}
	binary, e := a.executable()
	if e != nil {
		return 0, e
	}
	cmd := exec.CommandContext(ctx, binary, "-nostdin", "-hide_banner", "-i", path, "-map", "0:a:0", "-af", "loudnorm=print_format=json", "-f", "null", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return 0, publicError(ctx.Err())
		}
		return 0, apicore.PreconditionFailed()
	}
	return parseLoudnorm(stderr.Bytes(), metric)
}
func parseLoudnorm(output []byte, metric api.LoudnessMeasurementMetric) (float64, error) {
	start := bytes.LastIndexByte(output, '{')
	end := bytes.LastIndexByte(output, '}')
	if start < 0 || end < start {
		return 0, apicore.PreconditionFailed()
	}
	var values struct {
		Integrated string `json:"input_i"`
		TruePeak   string `json:"input_tp"`
	}
	if json.Unmarshal(output[start:end+1], &values) != nil {
		return 0, apicore.PreconditionFailed()
	}
	text := values.Integrated
	if metric == "truePeakDbtp" {
		text = values.TruePeak
	}
	v, e := strconv.ParseFloat(text, 64)
	if e != nil || !finite(v) {
		return 0, apicore.PreconditionFailed()
	}
	return v, nil
}
func (a FFmpegAdapter) Encode(ctx context.Context, input, output string, gain float64, profile api.DiscEncoding) error {
	binary, e := a.executable()
	if e != nil {
		return e
	}
	args, e := encodingArguments(input, output, gain, profile)
	if e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return publicError(ctx.Err())
		}
		return apicore.PreconditionFailed()
	}
	return nil
}
func encodingArguments(input, output string, gain float64, profile api.DiscEncoding) ([]string, error) {
	codec := ""
	mux := ""
	switch profile.Format {
	case "flac":
		codec = "flac"
		mux = "flac"
	case "wav":
		codec = "pcm_s24le"
		mux = "wav"
	case "mp3":
		codec = "libmp3lame"
		mux = "mp3"
	case "aac":
		codec = "aac"
		mux = "ipod"
	case "alac":
		codec = "alac"
		mux = "ipod"
	default:
		return nil, apicore.InvalidRequest()
	}
	if !finite(gain) {
		return nil, apicore.InvalidRequest()
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", input, "-map", "0:a:0", "-map_metadata", "0", "-af", fmt.Sprintf("volume=%sdB", strconv.FormatFloat(gain, 'g', -1, 64)), "-c:a", codec}
	if profile.BitrateKbps != nil && *profile.BitrateKbps > 0 && (profile.Format == "mp3" || profile.Format == "aac") {
		args = append(args, "-b:a", strconv.Itoa(*profile.BitrateKbps)+"k")
	}
	return append(args, "-f", mux, output), nil
}

// EncodeKeptFormat writes a profile-less output in the format of extension.
func (a FFmpegAdapter) EncodeKeptFormat(ctx context.Context, input, output string, gain float64, extension string) error {
	binary, e := a.executable()
	if e != nil {
		return e
	}
	args, e := keptFormatArguments(input, output, gain, extension)
	if e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	if e = cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return publicError(ctx.Err())
		}
		return apicore.PreconditionFailed()
	}
	return nil
}

// keptFormatArguments follows the legacy normaliser: attached pictures are kept
// where the container can store them, and the codec follows the extension.
func keptFormatArguments(input, output string, gain float64, extension string) ([]string, error) {
	if !finite(gain) {
		return nil, apicore.InvalidRequest()
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-i", input, "-af", "volume=" + strconv.FormatFloat(gain, 'f', -1, 64) + "dB", "-map", "0:a"}
	switch extension {
	case ".mp4":
		args = append(args, "-map", "0:v?", "-c:v", "copy")
	case ".mp3", ".flac", ".m4a":
		args = append(args, "-map", "0:v?", "-map", "-0:V?", "-c:v", "copy")
	}
	switch extension {
	case ".flac":
		args = append(args, "-c:a", "flac")
	case ".wav":
		args = append(args, "-c:a", "pcm_s16le", "-vn")
	case ".m4a", ".mp4":
		args = append(args, "-c:a", "aac", "-b:a", "256k")
	case ".mp3":
		args = append(args, "-c:a", "libmp3lame", "-q:a", "2")
	}
	return append(args, "-y", output), nil
}
