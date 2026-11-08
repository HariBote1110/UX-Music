package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"ux-music-sidecar/internal/migration"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// migrateLegacyLibrary converts a legacy data folder into the contract collections once, at runtime start. It runs
// only while no migration marker exists and a legacy library.json is present. Once a marker exists it does nothing:
// the legacy store rewrites its JSON mirrors on every save, so Apply would reject the changed inputs.
func migrateLegacyLibrary(ctx context.Context, repo repository.Repository, dataDir string, now func() time.Time) error {
	marked, err := hasMigrationMarker(ctx, repo)
	if err != nil || marked {
		return err
	}
	if _, err = os.Stat(filepath.Join(dataDir, "library.json")); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// The same directory the pairing and device services read credentials from.
	secrets, err := repository.OpenFileSecretStore(filepath.Join(dataDir, "secrets"))
	if err != nil {
		return fmt.Errorf("legacy migration: %w", err)
	}
	result, err := (migration.Migrator{Secrets: secrets, Now: now}).Apply(ctx, repo, dataDir, filepath.Join(dataDir, "migration-backup"))
	if err != nil {
		return fmt.Errorf("legacy migration: %w", err)
	}
	slog.Info("legacy library migrated", "issues", len(result.Issues), "already_applied", result.AlreadyApplied)
	return nil
}

// hasMigrationMarker reports whether a legacy migration has already completed on this repository.
func hasMigrationMarker(ctx context.Context, repo repository.Repository) (bool, error) {
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		return false, err
	}
	page, _ := snap.List(storage.Migrations, repository.ListOptions{})
	err = errors.Join(snap.Err(), snap.Close())
	return len(page) > 0, err
}
