package libraryjobs

import (
	"encoding/json"
	"strings"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func resultActions(t *testing.T, f *fixture, j api.Job) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, row := range entities(t, f, storage.JobItems) {
		if !strings.HasPrefix(row.ID, j.JobId+"/") {
			continue
		}
		var page api.JobItemPage
		if e := json.Unmarshal(row.Value, &page); e != nil {
			t.Fatal(e)
		}
		for _, item := range page.Items {
			if item.Result == nil {
				t.Fatal("missing LibraryItemResult")
			}
			v, e := item.Result.AsLibraryItemResult()
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "LibraryItemResult", v)
			out[v.TrackId] = string(v.Action)
		}
	}
	return out
}
func TestLibraryItemResults(t *testing.T) {
	f := setup(t, 1)
	j := scan(t, f)
	first := resultActions(t, f, j)
	if len(first) != 1 {
		t.Fatal(first)
	}
	var id string
	for key, action := range first {
		id = key
		if action != "added" {
			t.Fatal(action)
		}
	}
	f.c.RequestID = "unchanged"
	if resultActions(t, f, scan(t, f))[id] != "unchanged" {
		t.Fatal("unchanged action")
	}
	f.scanner.mu.Lock()
	songs := f.scanner.songs
	f.scanner.songs = nil
	f.scanner.mu.Unlock()
	f.c.RequestID = "missing"
	if resultActions(t, f, scan(t, f))[id] != "locatorRemoved" {
		t.Fatal("locator action")
	}
	f.scanner.mu.Lock()
	f.scanner.songs = songs
	f.scanner.mu.Unlock()
	f.c.RequestID = "restored"
	if resultActions(t, f, scan(t, f))[id] != "updated" {
		t.Fatal("updated action")
	}
}
func TestDeleteWritesTombstones(t *testing.T) {
	for _, mode := range []api.TrackDeletionMode{"removeMembership", "trashLocalFile"} {
		t.Run(string(mode), func(t *testing.T) {
			f := setup(t, 1)
			scan(t, f)
			expected := map[string]bool{}
			ids := []string{}
			for _, col := range []string{storage.Tracks, storage.Albums, storage.Artists} {
				for _, row := range entities(t, f, col) {
					expected[col+"/"+row.ID] = true
					if col == storage.Tracks {
						ids = append(ids, row.ID)
					}
				}
			}
			f.c.RequestID = "delete"
			j, e := f.s.DeleteTracks(ctx, f.c, api.DeleteTracksRequest{Body: api.TrackDeletion{Mode: mode, TrackIds: ids, ExpectedRevision: revision(t, f)}})
			if e != nil {
				t.Fatal(e)
			}
			wait(t, f, j)
			rows := entities(t, f, storage.Tombstones)
			if len(rows) != len(expected) {
				t.Fatalf("tombstones=%d want=%d", len(rows), len(expected))
			}
			for _, row := range rows {
				var v api.TombstoneRecord
				if e = json.Unmarshal(row.Value, &v); e != nil {
					t.Fatal(e)
				}
				valid(t, "TombstoneRecord", v)
				if !expected[row.ID] || v.Collection+"/"+v.EntityId != row.ID || !v.DeletedAt.Equal(f.s.options.Clock()) || v.OwnerDeviceId == nil || *v.OwnerDeviceId != "dev_host" {
					t.Fatal(v)
				}
				f.r.mu.Lock()
				batches := append([]repository.CommitRequest{}, f.r.batches...)
				f.r.mu.Unlock()
				found := false
				for _, batch := range batches {
					for _, change := range batch.ChangeLog {
						if change.Delete && change.Collection == v.Collection && change.ID == v.EntityId {
							nextRevision, _ := next(batch.ExpectedRevision)
							if v.Revision != nextRevision {
								t.Fatal(v)
							}
							for _, entity := range batch.Entities {
								if entity.Collection == storage.Tombstones && entity.ID == row.ID {
									found = true
								}
							}
						}
					}
				}
				if !found {
					t.Fatal("tombstone not in deleting commit")
				}
			}
			wantAction := "removed"
			if mode == "trashLocalFile" {
				wantAction = "fileDeleted"
			}
			for _, action := range resultActions(t, f, j) {
				if action != wantAction {
					t.Fatal(action)
				}
			}

		})
	}
}

func TestLibraryImportItemResult(t *testing.T) {
	f := setup(t, 1)
	f.grants.paths = []string{f.scanner.songs[0].Path}
	f.grants.kind = "file"
	j, e := f.s.ImportLocalFiles(ctx, f.c, api.ImportLocalFilesRequest{Body: api.LocalFileImport{Purpose: "track", GrantIds: []string{"grant"}}})
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, j)
	actions := resultActions(t, f, j)
	if len(actions) != 1 {
		t.Fatal(actions)
	}
	for _, action := range actions {
		if action != "added" {
			t.Fatal(action)
		}
	}
}
