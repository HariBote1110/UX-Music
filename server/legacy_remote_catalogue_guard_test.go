package server

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ux-music-sidecar/pkg/playqueue"
)

// The legacy remote catalogue read path and the queue's remote-track download
// path were removed in W2b. These guards keep them from coming back: the queue
// item must not carry sync-source fields, and no non-test server code may read
// the sync-remote-catalog store or call the removed download helpers.
func TestQueueItemHasNoSyncSourceFields(t *testing.T) {
	typ := reflect.TypeOf(playqueue.Item{})
	for i := 0; i < typ.NumField(); i++ {
		if name := typ.Field(i).Name; strings.HasPrefix(name, "SyncSource") {
			t.Fatalf("playqueue.Item.%s must be removed with the legacy remote-track download path", name)
		}
	}
}

func TestServerDoesNotReadLegacyRemoteCatalogue(t *testing.T) {
	forbidden := []string{
		"sync-remote-catalog",
		"syncRemoteCatalogStoreName",
		"syncRemoteLibrarySongs",
		"syncUnifiedRemoteSongs",
		"syncRemoteCatalogTrack",
		"DownloadSyncTrack",
		"SyncSourceDeviceID",
		"SyncSourceTrackID",
		"sync-track-download",
		"ux-sync-transfer-progress",
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob server sources: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		for _, token := range forbidden {
			if strings.Contains(string(data), token) {
				t.Errorf("%s still contains %q, which belongs to the removed legacy remote catalogue path", file, token)
			}
		}
	}
}
