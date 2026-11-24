package librarycatalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// platformGrants stands in for the platform grant table. It knows only the grants it has issued in
// this process, so migrated roots and grants issued before a restart are unknown to it.
func platformGrants(issued map[api.GrantId]string) func(context.Context, application.Caller, api.GrantId) (string, error) {
	return func(_ context.Context, _ application.Caller, g api.GrantId) (string, error) {
		p, ok := issued[g]
		if !ok {
			return "", apicore.NotFound()
		}
		return p, nil
	}
}

func openRootsRepo(t *testing.T, dir string) *observedRepo {
	t.Helper()
	r, e := repository.Open(dir, repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	return &observedRepo{Repository: r}
}

func rootsCatalog(o *observedRepo, grants func(context.Context, application.Caller, api.GrantId) (string, error)) *Catalog {
	return New(Options{Repository: o, Clock: func() time.Time { return time.Unix(1800000000, 0) }, Stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }, ResolveGrant: grants})
}

// seedMigratedRoots writes library roots the way the legacy migration does: the grant id equals the root id.
// Revision is the repository revision the seed commits at, so the caller must pass the revision it expects.
func seedMigratedRoots(t *testing.T, o *observedRepo, paths ...string) {
	t.Helper()
	var entities []repository.EntityChange
	for _, path := range paths {
		id := "root_" + digest(path)[:24]
		entities = append(entities,
			repository.EntityChange{Collection: storage.LibraryRoots, ID: id, Value: raw(api.LibraryRoot{RootId: id, GrantId: id, DisplayName: filepath.Base(path)})},
			repository.EntityChange{Collection: storage.LibraryRootLocators, ID: id, Value: raw(api.FileLocator{Path: path})},
		)
	}
	if _, e := o.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: entities}); e != nil {
		t.Fatal(e)
	}
}

func rootSetRequest(revision api.Revision, grants ...api.GrantId) api.SetLibraryRootsRequest {
	if grants == nil {
		grants = []api.GrantId{}
	}
	return api.SetLibraryRootsRequest{Body: api.LibraryRootsSet{ExpectedRevision: revision, GrantIds: grants}}
}

func grantIDsOf(roots []api.LibraryRoot) []api.GrantId {
	out := []api.GrantId{}
	for _, root := range roots {
		out = append(out, root.GrantId)
	}
	return out
}

func localCaller(id string) application.Caller {
	return application.Caller{Principal: apicore.LocalPrincipal(), RequestID: id}
}

func TestMigratedRootGrantsAreAcceptedBySetLibraryRoots(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedMigratedRoots(t, o, "/music/a")
	c := rootsCatalog(o, platformGrants(nil))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-1"), api.GetLibraryRootsRequest{})
	if e != nil || len(got.Roots) != 1 {
		t.Fatal("get roots", got, e)
	}
	v, e := c.SetLibraryRoots(ctx, localCaller("set-1"), rootSetRequest(got.Revision, grantIDsOf(got.Roots)...))
	if e != nil {
		t.Fatalf("setLibraryRoots with getLibraryRoots grant ids: %v", e)
	}
	if len(v.Roots) != 1 || v.Roots[0].RootId != got.Roots[0].RootId || v.Roots[0].GrantId != got.Roots[0].GrantId {
		t.Fatal("roots changed", v)
	}
}

func TestRootGrantsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	first := openRootsRepo(t, dir)
	selected := api.GrantId("grant_selected")
	c := rootsCatalog(first, platformGrants(map[api.GrantId]string{selected: "/music/b"}))
	v, e := c.SetLibraryRoots(ctx, localCaller("select-1"), rootSetRequest("0", selected))
	if e != nil {
		t.Fatal(e)
	}
	first.Close()

	// A restart empties the in-memory platform grant table; the persisted root must still resolve.
	second := openRootsRepo(t, dir)
	defer second.Close()
	c = rootsCatalog(second, platformGrants(nil))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-2"), api.GetLibraryRootsRequest{})
	if e != nil || len(got.Roots) != 1 || got.Roots[0].GrantId != v.Roots[0].GrantId {
		t.Fatal("roots after restart", got, e)
	}
	if _, e = c.SetLibraryRoots(ctx, localCaller("set-2"), rootSetRequest(got.Revision, grantIDsOf(got.Roots)...)); e != nil {
		t.Fatalf("setLibraryRoots after restart: %v", e)
	}
}

func TestOmittingRootGrantRemovesRoot(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedMigratedRoots(t, o, "/music/a", "/music/b")
	c := rootsCatalog(o, platformGrants(nil))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-3"), api.GetLibraryRootsRequest{})
	if e != nil || len(got.Roots) != 2 {
		t.Fatal("get roots", got, e)
	}
	keep := got.Roots[0].GrantId
	v, e := c.SetLibraryRoots(ctx, localCaller("set-3"), rootSetRequest(got.Revision, keep))
	if e != nil {
		t.Fatalf("drop one root: %v", e)
	}
	if len(v.Roots) != 1 || v.Roots[0].GrantId != keep {
		t.Fatal("kept roots", v)
	}
	after, e := c.GetLibraryRoots(ctx, localCaller("get-4"), api.GetLibraryRootsRequest{})
	if e != nil || len(after.Roots) != 1 || after.Roots[0].GrantId != keep {
		t.Fatal("stored roots after removal", after, e)
	}
}

func TestEmptyRootGrantRejected(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	c := rootsCatalog(o, platformGrants(map[api.GrantId]string{"": "/music/a"}))
	_, e := c.SetLibraryRoots(ctx, localCaller("set-8"), rootSetRequest("0", ""))
	code(t, e, "invalid_request")
}

func TestUnknownGrantStillRejectedWithRoots(t *testing.T) {
	o := openRootsRepo(t, t.TempDir())
	defer o.Close()
	seedMigratedRoots(t, o, "/music/a")
	c := rootsCatalog(o, platformGrants(nil))
	got, e := c.GetLibraryRoots(ctx, localCaller("get-5"), api.GetLibraryRootsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.SetLibraryRoots(ctx, localCaller("set-5"), rootSetRequest(got.Revision, "grant_foreign"))
	code(t, e, "not_found")
}
