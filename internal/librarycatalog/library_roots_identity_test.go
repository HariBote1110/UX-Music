package librarycatalog

import (
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Root ids written by the legacy migration have the form kind_hex, not digest(path). These tests seed such
// ids explicitly so that a root whose id is not the one SetLibraryRoots would derive is still kept as-is.
const (
	migratedRootA = "root_3d0d96ee3d0d96ee3d0d96ee3d0d96ee"
	migratedRootB = "root_eae4e90eeae4e90eeae4e90eeae4e90e"
)

// seedRootsWithIDs writes roots under the given ids, each with its grant id equal to the root id as the migration does.
func seedRootsWithIDs(t *testing.T, o *observedRepo, roots map[string]string) {
	t.Helper()
	var entities []repository.EntityChange
	for id, path := range roots {
		entities = append(entities,
			repository.EntityChange{Collection: storage.LibraryRoots, ID: id, Value: raw(api.LibraryRoot{RootId: id, GrantId: id, DisplayName: filepath.Base(path)})},
			repository.EntityChange{Collection: storage.LibraryRootLocators, ID: id, Value: raw(api.FileLocator{Path: path})},
		)
	}
	if _, e := o.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: entities}); e != nil {
		t.Fatal(e)
	}
}

func rootByGrant(t *testing.T, roots []api.LibraryRoot, grant api.GrantId) api.LibraryRoot {
	t.Helper()
	for _, root := range roots {
		if root.GrantId == grant {
			return root
		}
	}
	t.Fatalf("no root with grant %q in %v", grant, roots)
	return api.LibraryRoot{}
}

func TestSetIdenticalRootListKeepsRootID(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedRootsWithIDs(t, o, map[string]string{migratedRootA: "/music/a"})
	c := rootsCatalog(o, platformGrants(nil))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-id-1"), api.GetLibraryRootsRequest{})
	if e != nil || len(got.Roots) != 1 {
		t.Fatal("get roots", got, e)
	}
	v, e := c.SetLibraryRoots(ctx, localCaller("set-id-1"), rootSetRequest(got.Revision, migratedRootA))
	if e != nil {
		t.Fatalf("setLibraryRoots with the same grant list: %v", e)
	}
	if len(v.Roots) != 1 || v.Roots[0].RootId != migratedRootA {
		t.Fatal("root id changed for an identical list", v)
	}
}

func TestAddingRootKeepsExistingRootIDAndRemovingItKeepsIt(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedRootsWithIDs(t, o, map[string]string{migratedRootA: "/music/a"})
	selected := api.GrantId("grant_b")
	c := rootsCatalog(o, platformGrants(map[api.GrantId]string{selected: "/music/b"}))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-id-2"), api.GetLibraryRootsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	added, e := c.SetLibraryRoots(ctx, localCaller("set-id-2"), rootSetRequest(got.Revision, migratedRootA, selected))
	if e != nil {
		t.Fatalf("add a second root: %v", e)
	}
	if len(added.Roots) != 2 {
		t.Fatal("roots after add", added)
	}
	if first := rootByGrant(t, added.Roots, migratedRootA); first.RootId != migratedRootA {
		t.Fatal("first root id changed after adding a second root", first)
	}
	second := rootByGrant(t, added.Roots, selected)
	if second.RootId == "" || second.RootId == migratedRootA {
		t.Fatal("second root has no distinct id", second)
	}

	// Only the first root is kept: the second is removed and the first keeps its id.
	onlyFirst, e := c.SetLibraryRoots(ctx, localCaller("set-id-3"), rootSetRequest(added.Revision, migratedRootA))
	if e != nil {
		t.Fatalf("remove the second root: %v", e)
	}
	if len(onlyFirst.Roots) != 1 || onlyFirst.Roots[0].RootId != migratedRootA {
		t.Fatal("roots after removal", onlyFirst)
	}
}

func TestNewGrantForExistingPathKeepsExistingRoot(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedRootsWithIDs(t, o, map[string]string{migratedRootA: "/music/a"})
	again := api.GrantId("grant_a_again")
	c := rootsCatalog(o, platformGrants(map[api.GrantId]string{again: "/music/a"}))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-id-4"), api.GetLibraryRootsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	v, e := c.SetLibraryRoots(ctx, localCaller("set-id-4"), rootSetRequest(got.Revision, again))
	if e != nil {
		t.Fatalf("set a new grant for an existing path: %v", e)
	}
	if len(v.Roots) != 1 || v.Roots[0].RootId != migratedRootA || v.Roots[0].GrantId != migratedRootA {
		t.Fatal("duplicate or re-keyed root for an existing path", v)
	}
}
