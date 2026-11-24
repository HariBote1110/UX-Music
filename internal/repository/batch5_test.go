package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublishIsolatesPanickingSubscriber(t *testing.T) {
	var subs subscribers
	var got []string
	subs.add(func(CommitResult) { panic("subscriber boom") })
	subs.add(func(r CommitResult) { got = append(got, r.Revision) })
	subs.publish(CommitResult{Revision: "3"})
	if len(got) != 1 || got[0] != "3" {
		t.Fatalf("later subscriber did not observe the commit: %v", got)
	}
}

func TestSyncDirectoryRejectsRegularFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := syncDirectory(file); err == nil {
		t.Fatal("syncing a regular file reported success")
	}
	if err := syncDirectory(dir); err != nil {
		t.Fatalf("syncing a directory failed: %v", err)
	}
}
