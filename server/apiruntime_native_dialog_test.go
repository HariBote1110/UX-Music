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

// decodeRuntimeResult reads the operation result from a response envelope.
func decodeRuntimeResult[T any](t *testing.T, response any) T {
	t.Helper()
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Result T `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Result
}

func TestRuntimeFileDialogGrantResolvesInLibraryRoots(t *testing.T) {
	dir := t.TempDir()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), FileDialog: folderPresenter{dir}})
	selected := decodeRuntimeResult[api.FileSelection](t, invokeRuntime(t, r, "selectLocalFiles", "runtime-root", map[string]any{"body": map[string]string{"kind": "folder", "purpose": "libraryRoot"}}).Body)
	if selected.Status != "selected" || len(selected.Grants) != 1 {
		t.Fatalf("selection=%+v", selected)
	}
	roots := decodeRuntimeResult[api.LibraryRoots](t, invokeRuntime(t, r, "getLibraryRoots", "runtime-roots-get", map[string]any{}).Body)
	updated := decodeRuntimeResult[api.LibraryRoots](t, invokeRuntime(t, r, "setLibraryRoots", "runtime-roots-set", map[string]any{"body": map[string]any{"expectedRevision": roots.Revision, "grantIds": []string{selected.Grants[0].GrantId}}}).Body)
	if len(updated.Roots) != 1 || !updated.Roots[0].Available {
		t.Fatalf("roots=%+v", updated.Roots)
	}
}
