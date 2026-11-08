package server

import (
	"context"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/platformservice"
)

// wailsDialogPresenter answers selectLocalFiles in the Wails desktop app by
// opening the Wails-backed dialogs. It returns paths only: platformservice
// mints and registers the grants, exactly as it does for the native host.
type wailsDialogPresenter struct {
	dialogs DialogProvider
	// context supplies the Wails context. It is read at call time because the
	// runtime is built before Wails calls Startup and so before a.ctx exists.
	context func() context.Context
}

var _ platformservice.DialogPresenter = wailsDialogPresenter{}

func newWailsDialogPresenter(app *App) wailsDialogPresenter {
	return wailsDialogPresenter{dialogs: wailsDialogProvider{}, context: func() context.Context { return app.ctx }}
}

// Select opens the dialog for the request kind. An empty answer is a
// cancellation and yields no paths and no error. A cancelled request context
// returns immediately; the native dialog itself stays open until the user
// answers it.
func (p wailsDialogPresenter) Select(ctx context.Context, r api.FileSelectionRequest) ([]string, error) {
	dialogCtx := p.context()
	if dialogCtx == nil {
		return nil, ErrGUIRequired
	}
	opts := DialogOptions{}
	if r.Filters != nil {
		for _, pattern := range *r.Filters {
			opts.Filters = append(opts.Filters, FileFilter{DisplayName: pattern, Pattern: pattern})
		}
	}
	type answer struct {
		paths []string
		err   error
	}
	answered := make(chan answer, 1)
	go func() {
		paths, err := p.open(dialogCtx, r.Kind, opts)
		answered <- answer{paths, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case a := <-answered:
		return a.paths, a.err
	}
}

func (p wailsDialogPresenter) open(ctx context.Context, kind api.FileSelectionRequestKind, opts DialogOptions) ([]string, error) {
	switch kind {
	case api.FileSelectionRequestKindFiles:
		return p.dialogs.OpenMultipleFilesDialog(ctx, opts)
	case api.FileSelectionRequestKindFolder:
		path, err := p.dialogs.OpenDirectoryDialog(ctx, opts)
		return singleSelectedPath(path, err)
	default:
		path, err := p.dialogs.OpenFileDialog(ctx, opts)
		return singleSelectedPath(path, err)
	}
}

func singleSelectedPath(path string, err error) ([]string, error) {
	if err != nil || path == "" {
		return nil, err
	}
	return []string{path}, nil
}
