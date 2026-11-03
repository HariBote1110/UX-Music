package uploadservice

import (
	"context"
	"io"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) OpenAsset(ctx context.Context, id string) (io.ReadSeekCloser, api.Asset, error) {
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		return nil, api.Asset{}, failure(e)
	}
	a, ok, e := read[api.Asset](snap, storage.Assets, id)
	snap.Close()
	if e != nil {
		return nil, a, e
	}
	if !ok {
		return nil, a, apicore.NotFound()
	}
	f, e := s.o.Store.OpenBlob(ctx, a.Sha256)
	if e != nil {
		if ctx.Err() != nil {
			return nil, api.Asset{}, failure(ctx.Err())
		}
		return nil, api.Asset{}, apicore.NotFound()
	}
	return f, a, nil
}
func (s *Service) AssetPath(ctx context.Context, id string) (string, error) {
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		return "", failure(e)
	}
	a, ok, e := read[api.Asset](snap, storage.Assets, id)
	snap.Close()
	if e != nil {
		return "", e
	}
	if !ok {
		return "", apicore.NotFound()
	}
	p, e := s.o.Store.BlobPath(ctx, a.Sha256)
	if e != nil {
		if ctx.Err() != nil {
			return "", failure(ctx.Err())
		}
		return "", apicore.NotFound()
	}
	return p, nil
}
