package parity

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeEmpty(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanDiskFindsOnlyScannerExtensions(t *testing.T) {
	root := t.TempDir()
	writeEmpty(t, filepath.Join(root, "a.wav"))
	writeEmpty(t, filepath.Join(root, "B.MP3"))
	writeEmpty(t, filepath.Join(root, "notes.txt"))
	writeEmpty(t, filepath.Join(root, ".ux-metadata-cover.wav"))
	writeEmpty(t, filepath.Join(root, "sub", "d.flac"))
	got, err := ScanDisk([]string{root, filepath.Join(root, "missing")})
	if err != nil {
		t.Fatalf("ScanDisk: %v", err)
	}
	want := []string{
		filepath.Join(root, "B.MP3"),
		filepath.Join(root, "a.wav"),
		filepath.Join(root, "sub", "d.flac"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanDisk = %v, want %v", got, want)
	}
}

func TestCompareDiskFilesCountsMatchedAndMissing(t *testing.T) {
	files := []string{"/lib/a.wav", "/lib/b.wav", "/lib/c.wav"}
	idByPath := map[string]string{"/lib/a.wav": "t1", "/lib/b.wav": "t2"}
	localByID := map[string]bool{"t1": true, "t2": false, "t3": true}
	got := CompareDiskFiles(files, idByPath, localByID)
	if got.OnDisk != 3 || got.TracksWithLocalFile != 2 || got.Matched != 1 {
		t.Fatalf("counts = %+v", got)
	}
	if got.MissingFromContract != 2 {
		t.Fatalf("MissingFromContract = %d, want 2 (b.wav has no local contract track, c.wav has no legacy track)", got.MissingFromContract)
	}
	if want := []string{"/lib/b.wav", "/lib/c.wav"}; !reflect.DeepEqual(got.MissingFirst, want) {
		t.Fatalf("MissingFirst = %v, want %v", got.MissingFirst, want)
	}
	if got.ContractWithoutDiskFile != 1 {
		t.Fatalf("ContractWithoutDiskFile = %d, want 1 (t3)", got.ContractWithoutDiskFile)
	}
}

func TestCompareDiskFilesCapsMissingList(t *testing.T) {
	var files []string
	for i := 0; i < 25; i++ {
		files = append(files, filepath.Join("/lib", "f"+string(rune('a'+i))+".wav"))
	}
	got := CompareDiskFiles(files, map[string]string{}, map[string]bool{})
	if got.MissingFromContract != 25 || len(got.MissingFirst) != listCap {
		t.Fatalf("MissingFromContract = %d, len(MissingFirst) = %d; want 25 and %d", got.MissingFromContract, len(got.MissingFirst), listCap)
	}
}
