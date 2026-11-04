package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func RunSyncCLI(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "--sync-reset-test-data":
		result, err := ResetSyncTestData()
		if err != nil {
			return true, err
		}
		return true, writeSyncCLIJSON(result)
	case "--sync-pair", "--sync-auto-once", "--sync-pull", "--sync-pull-one", "--pairing-create", "--pairing-list", "--pairing-approve", "--pairing-reject":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		transport, closeTransport, err := openCLITransport(ctx)
		if err != nil {
			return true, err
		}
		defer closeTransport()
		return true, runServiceCLI(ctx, transport, args, os.Stdin, os.Stdout)
	case "--serve":
		return true, RunHeadlessServe()
	case "--sync-serve":
		// Deprecated alias for --serve, kept so existing verification scripts
		// and launchd plists keep working. See markdown/appletv-servermode-plan.md
		// Phase 0-2.
		fmt.Println("[Serve] --sync-serve is deprecated; use --serve instead.")
		return true, RunHeadlessServe()
	case "--install-agent":
		if err := installLaunchAgent(); err != nil {
			return true, err
		}
		fmt.Println("[Serve] installed and bootstrapped com.uxmusic.serve LaunchAgent")
		return true, nil
	case "--uninstall-agent":
		if err := uninstallLaunchAgent(); err != nil {
			return true, err
		}
		fmt.Println("[Serve] booted out and removed com.uxmusic.serve LaunchAgent")
		return true, nil
	default:
		return false, nil
	}
}

func writeSyncCLIJSON(value interface{}) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
