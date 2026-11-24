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

// maxArtworkBytes is the largest artwork loadArtwork will serve; storing
// anything bigger would persist bytes that can never be read back.
const maxArtworkBytes = 32 << 20

func (c *Composition) storeArtwork(ctx context.Context, id string, b []byte) error {
	if len(b) > maxArtworkBytes {
		return apicore.InvalidRequest()
	}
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
	// The artwork ID is content addressed: the asset record must name the
	// blob this ID was minted from, not some other asset's bytes.
	if len(asset.Sha256) != 64 || asset.Sha256[:32] != id[4:] {
		return nil, apicore.InternalError()
	}
	file, err := c.blobs.OpenBlob(ctx, asset.Sha256)
	if err != nil {
		return nil, apicore.InternalError()
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxArtworkBytes+1))
	if err != nil || len(b) > maxArtworkBytes {
		return nil, apicore.InternalError()
	}
	// Content addressing only holds if the stored bytes still hash to the
	// key they are served under; bit-rot or a swapped blob must not be
	// served as the artwork.
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != asset.Sha256 {
		return nil, apicore.InternalError()
	}
	return b, nil
}
