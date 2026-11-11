package server

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestLegacyPlaySyncPathsStayRemoved keeps the retired play-event sync path out of the non-test server
// code. A play is recorded once as a contract observation and reaches peers only through runSync, so
// the legacy route, the legacy event store and the legacy playcounts store must not be written again.
func TestLegacyPlaySyncPathsStayRemoved(t *testing.T) {
	forbiddenRoutes := []string{
		"/v1/sync/library/events",
		"/v1/remote/play-event",
	}
	legacyStoreWrite := regexp.MustCompile(`\.Save\(\s*("sync-play-events"|"playcounts"|syncPlayEventsStoreName)`)

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("list server sources: %v", err)
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		checked++
		text := string(data)
		for _, route := range forbiddenRoutes {
			if strings.Contains(text, route) {
				t.Errorf("%s still mentions the retired route %s", file, route)
			}
		}
		for i, line := range strings.Split(text, "\n") {
			if legacyStoreWrite.MatchString(line) {
				t.Errorf("%s:%d writes a retired play store: %s", file, i+1, strings.TrimSpace(line))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test server sources were checked")
	}
}
