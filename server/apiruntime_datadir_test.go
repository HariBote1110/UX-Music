package server

import (
	"path/filepath"
	"testing"
	"ux-music-sidecar/internal/config"
)

func TestAppHelpersUseTemporaryData(t *testing.T) {
	for name, makeApp := range map[string]func(*testing.T){
		"queue":           func(t *testing.T) { newQueueTestApp(t) },
		"remoteCommand":   func(t *testing.T) { newRemoteCommandTestApp(t) },
		"park":            func(t *testing.T) { newParkTestApp(t) },
		"remotePlayEvent": func(t *testing.T) { newRemotePlayEventTestApp(t) },
	} {
		t.Run(name, func(t *testing.T) {
			makeApp(t)
			if !filepath.IsAbs(config.GetUserDataPath()) {
				t.Fatal("test helper retained a relative data directory")
			}
		})
	}
}
