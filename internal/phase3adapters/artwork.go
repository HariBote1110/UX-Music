package phase3adapters

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"regexp"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

var artworkID = regexp.MustCompile("^art_[a-f0-9]{32}$")

func (c *Composition) storeArtwork(ctx context.Context, id string, b []byte) error {
	sum := sha256.Sum256(b)
	hash := hex.EncodeToString(sum[:])
	if !artworkID.MatchString(id) || id != "art_"+hash[:32] {
		return apicore.InvalidRequest()
	}
	ref, err := c.blobs.Create(ctx)
	if err != nil {
		return apicore.InternalError()
	}
	defer c.blobs.RemoveStaging(context.WithoutCancel(ctx), ref)
	if err = c.blobs.Append(ctx, ref, 0, bytes.NewReader(b), int64(len(b))); err == nil {
		err = c.blobs.Promote(ctx, ref, hash)
	}
	if err != nil {
		return apicore.InternalError()
	}
	return nil
}
func (c *Composition) loadArtwork(ctx context.Context, id string) ([]byte, error) {
	if !artworkID.MatchString(id) {
		return nil, apicore.InvalidRequest()
	}
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return nil, apicore.InternalError()
	}
	asset, err := read[api.Asset](snap, storage.Assets, "ast_"+id[4:])
	snap.Close()
	if err != nil {
		return nil, err
	}
	file, err := c.blobs.OpenBlob(ctx, asset.Sha256)
	if err != nil {
		return nil, apicore.InternalError()
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, 32<<20+1))
	if err != nil || len(b) > 32<<20 {
		return nil, apicore.InternalError()
	}
	return b, nil
}
