package main

import (
	"errors"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
)

func TestResidentCLIRequiresInstanceLock(t *testing.T) {
	previous := config.GetUserDataPath()
	defer config.SetUserDataPath(previous)
	for _, verb := range []string{"--serve", "--sync-serve"} {
		t.Run(verb, func(t *testing.T) {
			dir := t.TempDir()
			config.SetUserDataPath(dir)
			called := false
			var conflict *instancelock.ConflictError
			for _, mode := range []string{"gui", "serve", "headless", "cli"} {
				t.Run(mode, func(t *testing.T) {
					release, err := instancelock.Acquire(dir, instancelock.Holder{App: "running-owner", Mode: mode})
					if err != nil {
						t.Fatal(err)
					}
					defer release()
					handled, err := runCLI([]string{verb}, func([]string) (bool, error) { called = true; return true, nil })
					if !handled || called || !errors.As(err, &conflict) {
						t.Fatalf("host started despite another owner: handled=%t called=%t err=%v", handled, called, err)
					}
				})
			}
			_, err := runCLI([]string{verb}, func([]string) (bool, error) {
				called = true
				other, err := instancelock.Acquire(dir, instancelock.Holder{App: "another-host", Mode: "gui"})
				if other != nil {
					other()
				}
				if !errors.As(err, &conflict) || conflict.Holder == nil || conflict.Holder.Mode != "serve" {
					t.Errorf("host callback has no resident lock: %v", err)
				}
				return true, nil
			})
			if err != nil || !called {
				t.Fatalf("standalone host callback: %v", err)
			}
			release, err := instancelock.Acquire(dir, instancelock.Holder{App: "next-host", Mode: "gui"})
			if err != nil {
				t.Fatal(err)
			}
			release()
		})
	}
}
