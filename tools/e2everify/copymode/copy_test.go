package copymode

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExcludedRules(t *testing.T) {
	cases := []struct {
		rel  string
		want bool
	}{
		{".instance.lock", true},
		{"ipc", true},
		{"ipc/api.sock", true},
		{"library.json.copying", true},
		{"Lyrics/a.lrc.copying", true},
		{"library.json", false},
		{"Lyrics/a.lrc", false},
		{"migration-backup/migration_x/library.json", false},
		{"ipcx/keep.json", false},
		{"sub/.instance.lock", false},
	}
	for _, c := range cases {
		if got := Excluded(c.rel); got != c.want {
			t.Errorf("Excluded(%q) = %t, want %t", c.rel, got, c.want)
		}
	}
}

func TestValidateInputRefusals(t *testing.T) {
	base := t.TempDir()

	missing := filepath.Join(base, "does-not-exist")
	if err := ValidateInput(missing); !errors.Is(err, ErrMissing) {
		t.Errorf("missing dir: got %v, want ErrMissing", err)
	}

	empty := filepath.Join(base, "empty")
	writeFile(t, filepath.Join(empty, "settings.json"), "{}")
	if err := ValidateInput(empty); !errors.Is(err, ErrNotRecognised) {
		t.Errorf("no library.json and no store: got %v, want ErrNotRecognised", err)
	}

	onlyExcluded := filepath.Join(base, "only-excluded")
	writeFile(t, filepath.Join(onlyExcluded, ".instance.lock"), "")
	writeFile(t, filepath.Join(onlyExcluded, "ipc", "api.sock"), "")
	if err := ValidateInput(onlyExcluded); !errors.Is(err, ErrNotRecognised) {
		t.Errorf("only excluded entries: got %v, want ErrNotRecognised", err)
	}

	legacy := filepath.Join(base, "legacy")
	writeFile(t, filepath.Join(legacy, "library.json"), "[]")
	if err := ValidateInput(legacy); err != nil {
		t.Errorf("legacy folder: unexpected error %v", err)
	}

	migrated := filepath.Join(base, "migrated")
	writeFile(t, filepath.Join(migrated, "repository.sqlite"), "x")
	if err := ValidateInput(migrated); err != nil {
		t.Errorf("migrated store: unexpected error %v", err)
	}

	backupOnly := filepath.Join(base, "backup-only")
	if err := os.MkdirAll(filepath.Join(backupOnly, "migration-backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ValidateInput(backupOnly); err != nil {
		t.Errorf("migration-backup folder: unexpected error %v", err)
	}
}

func TestCopyExcludesAndLeavesSourceUntouched(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	writeFile(t, filepath.Join(src, "library.json"), `[{"id":"a"}]`)
	writeFile(t, filepath.Join(src, "settings.json"), `{"libraryPath":"/x"}`)
	writeFile(t, filepath.Join(src, "Lyrics", "a.lrc"), "[00:01.00]hi")
	writeFile(t, filepath.Join(src, ".instance.lock"), "123")
	writeFile(t, filepath.Join(src, "ipc", "api.sock"), "sock")
	writeFile(t, filepath.Join(src, "library.json.copying"), "partial")
	writeFile(t, filepath.Join(src, "Lyrics", "b.lrc.copying"), "partial")

	dst := filepath.Join(t.TempDir(), "dst")
	stats, err := Copy(src, dst)
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}

	var got []string
	err = filepath.WalkDir(dst, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dst, path)
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	want := []string{"Lyrics/a.lrc", "library.json", "settings.json"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("copied files = %v, want %v", got, want)
	}
	if stats.Files != 3 {
		t.Errorf("stats.Files = %d, want 3", stats.Files)
	}
	if stats.Bytes <= 0 {
		t.Errorf("stats.Bytes = %d, want > 0", stats.Bytes)
	}
	if stats.Duration <= 0 {
		t.Errorf("stats.Duration = %v, want > 0", stats.Duration)
	}

	raw, err := os.ReadFile(filepath.Join(src, "library.json"))
	if err != nil || string(raw) != `[{"id":"a"}]` {
		t.Errorf("source library.json changed: %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(src, "ipc", "api.sock")); err != nil {
		t.Errorf("source ipc entry removed: %v", err)
	}
}

func TestCopyRefusesExistingDestination(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	writeFile(t, filepath.Join(src, "library.json"), "[]")
	dst := filepath.Join(t.TempDir(), "dst")
	writeFile(t, filepath.Join(dst, "old.txt"), "keep")
	if _, err := Copy(src, dst); err == nil {
		t.Errorf("Copy into an existing non-empty destination: want error")
	}
}
