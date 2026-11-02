package librarymetadata

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"ux-music-sidecar/internal/apicore"
)

type fileTransaction struct{ original, working, backup string }

func (t *fileTransaction) cleanup()       { _ = os.Remove(t.working); _ = os.Remove(t.backup) }
func (t *fileTransaction) install() error { defer t.cleanup(); return os.Rename(t.working, t.original) }
func copyFile(source, destination string, mode os.FileMode) error {
	in, e := os.Open(source)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(destination, os.O_WRONLY|os.O_TRUNC, mode.Perm())
	if e != nil {
		return e
	}
	_, e = io.Copy(out, in)
	if e == nil {
		e = out.Chmod(mode.Perm())
	}
	if e == nil {
		e = out.Sync()
	}
	closeErr := out.Close()
	if e == nil {
		e = closeErr
	}
	return e
}
func (s *Service) prepareFile(ctx context.Context, path string, w TagWrite) (tx *fileTransaction, err error) {
	path = canonical(path)
	info, e := os.Stat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() {
		return nil, apicore.MediaFormatUnavailable()
	}
	tx = &fileTransaction{original: path}
	defer func() {
		if err != nil && tx != nil {
			tx.cleanup()
		}
	}()
	working, e := os.CreateTemp(filepath.Dir(path), ".ux-metadata-working-*"+filepath.Ext(path))
	if e != nil {
		return nil, e
	}
	tx.working = working.Name()
	if e = working.Close(); e != nil {
		return tx, e
	}
	backup, e := os.CreateTemp(filepath.Dir(path), ".ux-metadata-backup-*")
	if e != nil {
		return tx, e
	}
	tx.backup = backup.Name()
	if e = backup.Close(); e != nil {
		return tx, e
	}
	if e = copyFile(path, tx.backup, info.Mode()); e != nil {
		return tx, e
	}
	if e = copyFile(path, tx.working, info.Mode()); e != nil {
		return tx, e
	}
	if e = s.options.Tags.Write(ctx, tx.working, w); e != nil {
		return tx, e
	}
	if ctx.Err() != nil {
		return tx, ctx.Err()
	}
	return tx, nil
}
