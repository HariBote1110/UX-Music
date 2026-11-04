package server

import (
	"context"
	"testing"
)

func TestLastRuntimeClosesRepository(t *testing.T) {
	dir := runtimeData(t)
	a := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	b := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	repo := a.repo
	a.Close()
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal("shared repository closed before last runtime")
	}
	snap.Close()
	b.Close()
	snap, err = repo.Snapshot(context.Background())
	if err == nil {
		snap.Close()
		t.Fatal("last runtime retained repository")
	}
}
