package normalize

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testFFmpeg(t *testing.T) string {
	t.Helper()
	p, err := NewNormalizer("", "").FFmpegExecutable()
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	return p
}

func TestNormalizationCoverSurvives(t *testing.T) {
	ff := testFFmpeg(t)
	for _, ext := range []string{".mp3", ".flac", ".m4a", ".mp4"} {
		for _, mode := range []string{"overwrite", "separate"} {
			t.Run(ext+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				cover := filepath.Join(dir, "cover.jpg")
				f, err := os.Create(cover)
				if err != nil {
					t.Fatal(err)
				}
				img := image.NewRGBA(image.Rect(0, 0, 16, 16))
				img.Set(0, 0, color.White)
				if err := jpeg.Encode(f, img, nil); err != nil {
					t.Fatal(err)
				}
				f.Close()
				source := filepath.Join(dir, "track"+ext)
				args := []string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-i", cover, "-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v", "attached_pic", "-y", source}
				if out, err := exec.Command(ff, args...).CombinedOutput(); err != nil {
					t.Fatalf("fixture: %v: %s", err, out)
				}
				n := NewNormalizer(ff, "")
				result := n.ApplyNormalization(NormalizeJob{FilePath: source, Gain: 2, Output: OutputSettings{Mode: mode, Path: filepath.Join(dir, "out")}})
				if !result.Success {
					t.Fatalf("normalise: %+v", result)
				}
				out, _ := exec.Command(ff, "-i", result.OutputPath).CombinedOutput()
				if !strings.Contains(string(out), "attached pic") {
					t.Fatalf("cover missing: %s", out)
				}
			})
		}
	}
}

func TestNormalizationBasePathBoundary(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nfor last; do :; done\nprintf audio > \"$last\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	n := NewNormalizer(fake, "")
	source := filepath.Join(dir, "Music2", "track.wav")
	output := filepath.Join(dir, "out")
	result := n.ApplyNormalization(NormalizeJob{FilePath: source, BasePath: filepath.Join(dir, "Music"), Output: OutputSettings{Mode: "separate", Path: output}})
	if !result.Success || result.OutputPath != filepath.Join(output, "track.wav") {
		t.Fatalf("result: %+v", result)
	}
}

func TestNormalizationVideoAndWAV(t *testing.T) {
	ff := testFFmpeg(t)
	for _, mode := range []string{"separate", "overwrite"} {
		t.Run("video/"+mode, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "video.mp4")
			out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.1", "-f", "lavfi", "-i", "color=red:size=16x16:duration=0.1", "-map", "0:a", "-map", "1:v", "-c:v", "mpeg4", "-y", source).CombinedOutput()
			if err != nil {
				t.Fatalf("fixture: %v: %s", err, out)
			}
			result := NewNormalizer(ff, "").ApplyNormalization(NormalizeJob{FilePath: source, Output: OutputSettings{Mode: mode, Path: filepath.Join(dir, "out")}})
			if !result.Success {
				t.Fatalf("result: %+v", result)
			}
			out, _ = exec.Command(ff, "-hide_banner", "-i", result.OutputPath).CombinedOutput()
			if strings.Contains(string(out), "Video:") != (mode == "overwrite") {
				t.Fatalf("video streams: %s", out)
			}
		})
	}
	t.Run("wav", func(t *testing.T) {
		dir := t.TempDir()
		source := filepath.Join(dir, "audio.wav")
		if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.1", "-y", source).CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v: %s", err, out)
		}
		result := NewNormalizer(ff, "").ApplyNormalization(NormalizeJob{FilePath: source, Output: OutputSettings{Mode: "overwrite"}})
		if !result.Success {
			t.Fatalf("result: %+v", result)
		}
		out, _ := exec.Command(ff, "-hide_banner", "-i", result.OutputPath).CombinedOutput()
		if strings.Contains(string(out), "Video:") || !strings.Contains(string(out), "Audio:") {
			t.Fatalf("wav streams: %s", out)
		}
	})
}
