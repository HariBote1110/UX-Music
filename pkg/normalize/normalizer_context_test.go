package normalize

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizationCancelledContextLeavesOriginal(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "track.wav")
	os.WriteFile(source, []byte("original"), 0600)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := NewNormalizer("", "").ApplyNormalizationContext(ctx, NormalizeJob{FilePath: source, Output: OutputSettings{Mode: "overwrite"}})
	if result.Success || result.Error != "キャンセルしました" {
		t.Fatalf("result: %+v", result)
	}
	data, _ := os.ReadFile(source)
	if string(data) != "original" {
		t.Fatal("original changed")
	}
	if matches, _ := filepath.Glob(source + ".tmp*"); len(matches) != 0 {
		t.Fatalf("temporary files: %v", matches)
	}
	analysis := NewNormalizer("", "").AnalyzeLoudnessContext(ctx, source)
	if analysis.Success || analysis.Error != "キャンセルしました" {
		t.Fatalf("analysis: %+v", analysis)
	}
}
