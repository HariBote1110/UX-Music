// Command synctest is a head-less entry point for UX Music Sync verification.
//
// It exposes the same sync CLI as the GUI binary (via server.RunSyncCLI) but
// does NOT embed the renderer assets, so it can be built without the Wails
// front-end bundle on a verification node.
package main

import (
	"os"
	"path/filepath"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/server"
)

func main() {
	configDir, _ := os.UserConfigDir()
	dataDir := os.Getenv("UXM_USER_DATA_PATH")
	if dataDir == "" {
		dataDir = filepath.Join(configDir, "ux-music")
	}
	config.SetUserDataPath(dataDir)

	if handled, err := runCLI(os.Args[1:], server.RunSyncCLI); handled {
		if err != nil {
			println("Error:", err.Error())
			os.Exit(1)
		}
		return
	}

	println("usage: synctest --serve | --sync-serve | --sync-auto-once | --sync-pull <https-url> | --sync-pull-one <https-url> | --sync-pair <https-url> | --pairing-create | --pairing-list [session-id ...] | --pairing-approve <session-id> | --pairing-reject <session-id> | --sync-reset-test-data | --install-agent | --uninstall-agent")
	os.Exit(1)
}

func runCLI(args []string, run func([]string) (bool, error)) (bool, error) {
	if len(args) > 0 && (args[0] == "--serve" || args[0] == "--sync-serve") {
		release, err := instancelock.Acquire(config.GetUserDataPath(), instancelock.Holder{App: "synctest", Mode: "serve"})
		if err != nil {
			return true, err
		}
		defer release()
	}
	return run(args)
}
