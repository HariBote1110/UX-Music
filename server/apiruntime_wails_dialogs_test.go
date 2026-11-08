package server

import (
	"context"
	"errors"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
)

// fakeWailsDialogs records which Wails-backed dialog was opened and with what options.
type fakeWailsDialogs struct {
	calls []string
	opts  []DialogOptions
	file  string
	multi []string
	dir   string
	block chan struct{}
}

func (f *fakeWailsDialogs) record(name string, opts DialogOptions) {
	f.calls = append(f.calls, name)
	f.opts = append(f.opts, opts)
}

func (f *fakeWailsDialogs) OpenFileDialog(ctx context.Context, opts DialogOptions) (string, error) {
	f.record("file", opts)
	if f.block != nil {
		<-f.block
	}
	return f.file, nil
}

func (f *fakeWailsDialogs) OpenMultipleFilesDialog(ctx context.Context, opts DialogOptions) ([]string, error) {
	f.record("files", opts)
	return f.multi, nil
}

func (f *fakeWailsDialogs) OpenDirectoryDialog(ctx context.Context, opts DialogOptions) (string, error) {
	f.record("folder", opts)
	return f.dir, nil
}

func fakeWailsPresenter(d DialogProvider) wailsDialogPresenter {
	return wailsDialogPresenter{dialogs: d, context: func() context.Context { return context.Background() }}
}

func selectionRequest(kind api.FileSelectionRequestKind, filters ...string) api.FileSelectionRequest {
	req := api.FileSelectionRequest{Kind: kind, Purpose: api.FileSelectionRequestPurposeLibraryRoot}
	if filters != nil {
		req.Filters = &filters
	}
	return req
}

func TestWailsDialogPresenterRoutesKindsToMatchingDialog(t *testing.T) {
	cases := []struct {
		kind api.FileSelectionRequestKind
		want string
	}{
		{api.FileSelectionRequestKindFile, "file"},
		{api.FileSelectionRequestKindFiles, "files"},
		{api.FileSelectionRequestKindFolder, "folder"},
	}
	for _, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			fake := &fakeWailsDialogs{file: "/a", multi: []string{"/a"}, dir: "/a"}
			if _, err := fakeWailsPresenter(fake).Select(context.Background(), selectionRequest(tc.kind, "*.flac")); err != nil {
				t.Fatal(err)
			}
			if len(fake.calls) != 1 || fake.calls[0] != tc.want {
				t.Fatalf("dialog calls=%v, want [%s]", fake.calls, tc.want)
			}
			opts := fake.opts[0]
			if len(opts.Filters) != 1 || opts.Filters[0].Pattern != "*.flac" || opts.Filters[0].DisplayName != "*.flac" {
				t.Fatalf("filters=%+v", opts.Filters)
			}
		})
	}
}

func TestWailsDialogPresenterReturnsSelectedPaths(t *testing.T) {
	fake := &fakeWailsDialogs{file: "/music/a.flac", multi: []string{"/music/a.flac", "/music/b.flac"}, dir: "/music"}
	p := fakeWailsPresenter(fake)
	ctx := context.Background()

	paths, err := p.Select(ctx, selectionRequest(api.FileSelectionRequestKindFile))
	if err != nil || len(paths) != 1 || paths[0] != "/music/a.flac" {
		t.Fatalf("file paths=%v err=%v", paths, err)
	}
	paths, err = p.Select(ctx, selectionRequest(api.FileSelectionRequestKindFiles))
	if err != nil || len(paths) != 2 {
		t.Fatalf("files paths=%v err=%v", paths, err)
	}
	paths, err = p.Select(ctx, selectionRequest(api.FileSelectionRequestKindFolder))
	if err != nil || len(paths) != 1 || paths[0] != "/music" {
		t.Fatalf("folder paths=%v err=%v", paths, err)
	}
}

func TestWailsDialogPresenterEmptyAnswerIsCancelled(t *testing.T) {
	p := fakeWailsPresenter(&fakeWailsDialogs{})
	for _, kind := range []api.FileSelectionRequestKind{api.FileSelectionRequestKindFile, api.FileSelectionRequestKindFiles, api.FileSelectionRequestKindFolder} {
		paths, err := p.Select(context.Background(), selectionRequest(kind))
		if err != nil || len(paths) != 0 {
			t.Fatalf("%s: paths=%v err=%v, want cancelled (no paths, no error)", kind, paths, err)
		}
	}
}

func TestWailsDialogPresenterHonoursRequestCancellation(t *testing.T) {
	fake := &fakeWailsDialogs{block: make(chan struct{})}
	defer close(fake.block)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := fakeWailsPresenter(fake).Select(ctx, selectionRequest(api.FileSelectionRequestKindFile))
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("presenter kept waiting after the request was cancelled")
	}
}

func TestWailsStartPathInstallsDialogPresenter(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	app := &App{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wailsBindings(ctx, app)
	if _, ok := app.apiDialogs.(wailsDialogPresenter); !ok {
		t.Fatalf("apiDialogs=%T, want wailsDialogPresenter", app.apiDialogs)
	}
}

func TestHeadlessStartPathLeavesDialogPresenterUnset(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	previous := CurrentServerMode()
	SetServerMode(ModeHeadless)
	t.Cleanup(func() { SetServerMode(previous) })
	app := NewApp()
	app.startAPIRuntime(context.Background())
	t.Cleanup(func() {
		if app.apiRuntime != nil {
			app.apiRuntime.Close()
		}
	})
	if app.apiDialogs != nil {
		t.Fatalf("headless apiDialogs=%T, want nil", app.apiDialogs)
	}
}
