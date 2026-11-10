package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"ux-music-sidecar/tools/e2everify/matrix"
)

func TestPrintSummaryWritesOutputsRelativeToRepository(t *testing.T) {
	root := filepath.FromSlash("/Users/someone/repo")
	outDir := filepath.Join(root, "progress", "api-redesign", "verify", "latest")
	var buf bytes.Buffer
	printSummary(&buf, matrix.Report{}, root, outDir)
	want := "outputs: progress/api-redesign/verify/latest"
	if !strings.Contains(buf.String(), want+"\n") {
		t.Fatalf("console output does not contain %q:\n%s", want, buf.String())
	}
	if strings.Contains(buf.String(), root) {
		t.Fatalf("console output still names the absolute repository path:\n%s", buf.String())
	}
}
