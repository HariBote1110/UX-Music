package syncrunner

import (
	"encoding/json"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestCursorRecords(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	record := &recordingRepository{Repository: a.repo}
	a.service.options.Repository = record
	j := targetRun(t, a, b.id, "both", true, "cursors")
	if j.Status != "succeeded" {
		t.Fatal(string(raw(j)))
	}
	a.jobs.Close()
	snap, err := a.repo.Snapshot(background)
	require(t, err)
	records := map[string]api.SyncCheckpointRecord{}
	require(t, walk(snap, storage.SyncCheckpoints, func(row repository.Entity) error {
		var cp api.SyncCheckpointRecord
		require(t, json.Unmarshal(row.Value, &cp))
		validate(t, "SyncCheckpointRecord", cp)
		if cp.Kind != "snapshot" {
			if cp.Cursor == nil || *cp.Cursor == "" || cp.Direction == nil || cp.PeerDeviceId != b.id {
				t.Fatal("cursor not stored in checkpoint", cp)
			}
			if strings.Contains(cp.CheckpointId, "pull:") || strings.Contains(cp.CheckpointId, "push:") {
				t.Fatal("direction encoded in checkpoint identity")
			}
			records[string(*cp.Direction)] = cp
		}
		return nil
	}))
	for _, direction := range []string{"pull", "push"} {
		if _, ok := snap.Receipt("syncrunner:cursor:" + direction + ":" + b.id); ok {
			t.Fatal("cursor receipt survives")
		}
	}
	snap.Close()
	record.mu.Lock()
	for _, q := range record.commits {
		for _, r := range q.Receipts {
			if strings.Contains(r.Key, "cursor:") {
				t.Fatal("cursor receipt written", r.Key)
			}
		}
	}
	record.mu.Unlock()
	restarted := New(a.service.options)
	for _, direction := range []string{"pull", "push"} {
		cp, ok := records[direction]
		if !ok {
			t.Fatalf("missing %s checkpoint", direction)
		}
		saved, err := restarted.loadCursor(background, b.id, direction)
		require(t, err)
		if saved.Cursor != *cp.Cursor || saved.Revision != cp.Revision {
			t.Fatal("restart did not restore checkpoint")
		}
	}
	_, err = a.jobs.Get(background, apicore.LocalPrincipal(), j.JobId)
	require(t, err)
}
