package server

import (
	"context"
	"encoding/json"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

// folderPresenter stands in for a native host answering a folder dialog.
type folderPresenter struct{ dir string }

func (f folderPresenter) Select(context.Context, api.FileSelectionRequest) ([]string, error) {
	return []string{f.dir}, nil
}

func decodeRuntimeResult[T any](t *testing.T, result any) T {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRuntimeFileDialogGrantResolvesInLibraryRoots(t *testing.T) {
	dir := t.TempDir()
	r := runtimeFor(t, APIRuntimeOptions{FileDialog: folderPresenter{dir}})
	selected := decodeRuntimeResult[api.FileSelection](t, invokeRuntime(t, r, "selectLocalFiles", "runtime-root", map[string]any{"body": map[string]string{"kind": "folder", "purpose": "libraryRoot"}}).Result)
	if selected.Status != "selected" || len(selected.Grants) != 1 {
		t.Fatalf("selection=%+v", selected)
	}
	roots := decodeRuntimeResult[api.LibraryRoots](t, invokeRuntime(t, r, "getLibraryRoots", "runtime-roots-get", map[string]any{}).Result)
	updated := decodeRuntimeResult[api.LibraryRoots](t, invokeRuntime(t, r, "setLibraryRoots", "runtime-roots-set", map[string]any{"body": map[string]any{"expectedRevision": roots.Revision, "grantIds": []string{selected.Grants[0].GrantId}}}).Result)
	if len(updated.Roots) != 1 || !updated.Roots[0].Available {
		t.Fatalf("roots=%+v", updated.Roots)
	}
}
