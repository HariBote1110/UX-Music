package uploadservice

import (
	"context"
	"io"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// OpenCommittedUpload resolves an owned committed upload for the intended import purpose.
// Committed uploads remain readable after the staging deadline; no staging reference escapes.
func (s *Service) OpenCommittedUpload(ctx context.Context, c application.Caller, id string, expected api.UploadCreatePurpose) (io.ReadSeekCloser, api.Asset, error) {
	var zero api.Asset
	snap, err := s.o.Repository.Snapshot(ctx)
	if err != nil {
		return nil, zero, failure(err)
	}
	u, m, err := s.owned(snap, c, id)
	snap.Close()
	if err != nil {
		return nil, zero, err
	}
	if m.Purpose != expected {
		return nil, zero, apicore.PermissionDenied()
	}
	if u.State != "committed" {
		return nil, zero, apicore.PreconditionFailed()
	}
	if !validHash(u.ExpectedSha256) {
		return nil, zero, apicore.InternalError()
	}
	return s.OpenAsset(ctx, "ast_"+u.ExpectedSha256[:32])
}
