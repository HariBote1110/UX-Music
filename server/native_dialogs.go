package server

import (
	"context"
	"errors"
	"ux-music-sidecar/internal/nativebridge"
)

type nativeDialogProvider struct{ broker *nativebridge.DialogBroker }

func NewNativeDialogProvider(b *nativebridge.DialogBroker) DialogProvider {
	return nativeDialogProvider{b}
}
func (p nativeDialogProvider) request(ctx context.Context, kind string, opts DialogOptions) ([]string, error) {
	if p.broker == nil {
		return nil, ErrGUIRequired
	}
	paths, err := p.broker.Request(ctx, kind, opts)
	if errors.Is(err, nativebridge.ErrNoDialogHandler) {
		return nil, ErrGUIRequired
	}
	return paths, err
}
func (p nativeDialogProvider) OpenFileDialog(ctx context.Context, opts DialogOptions) (string, error) {
	paths, err := p.request(ctx, "openFile", opts)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}
func (p nativeDialogProvider) OpenMultipleFilesDialog(ctx context.Context, opts DialogOptions) ([]string, error) {
	return p.request(ctx, "openMultipleFiles", opts)
}
func (p nativeDialogProvider) OpenDirectoryDialog(ctx context.Context, opts DialogOptions) (string, error) {
	paths, err := p.request(ctx, "openDirectory", opts)
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}
