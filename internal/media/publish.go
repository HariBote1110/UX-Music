package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"strconv"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// PublishBlobAsset registers verified immutable bytes already in Blobs and issues a normal lease.
func (s *Service) PublishBlobAsset(ctx context.Context, c application.Caller, asset api.Asset) (api.MediaLease, error) {
	var zero api.MediaLease
	if s.options.Blobs == nil || s.options.Repository == nil {
		return zero, apicore.DependencyUnavailable()
	}
	if _, err := s.subject(ctx, c.Principal); err != nil {
		return zero, err
	}
	hash, err := hex.DecodeString(asset.Sha256)
	if err != nil || len(hash) != sha256.Size || asset.Sha256 != hex.EncodeToString(hash) || asset.AssetId != "ast_"+asset.Sha256[:32] {
		return zero, apicore.InvalidRequest()
	}
	if _, _, err = mime.ParseMediaType(asset.ContentType); err != nil {
		return zero, apicore.InvalidRequest()
	}
	file, err := s.options.Blobs.OpenBlob(ctx, asset.Sha256)
	if err != nil {
		return zero, apicore.NotFound()
	}
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx: ctx, reader: file})
	file.Close()
	if err != nil {
		return zero, err
	}
	if strconv.FormatInt(n, 10) != asset.ByteSize || hex.EncodeToString(h.Sum(nil)) != asset.Sha256 {
		return zero, apicore.PreconditionFailed()
	}
	if err = s.registerAsset(ctx, asset); err != nil {
		return zero, err
	}
	var ref api.MediaResource
	if err = ref.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: asset.AssetId}); err != nil {
		return zero, err
	}
	result, err := s.ResolveMedia(ctx, c, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: ref, Purpose: "download", AcceptedProfiles: []string{"original"}}})
	if err != nil {
		return zero, err
	}
	ready, err := result.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		return zero, apicore.DependencyUnavailable()
	}
	return ready.Lease, nil
}
