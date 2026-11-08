package libraryjobs

import (
	"context"
	"net/http"
	"strconv"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
)

// ArtworkStore retains immutable, content-addressed artwork bytes keyed by ArtworkId.
type ArtworkStore interface {
	Put(context.Context, string, []byte) error
}

// stagedCover describes one embedded cover already written to the artwork store.
type stagedCover struct {
	size        int
	contentType string
}

// stageCovers writes each distinct embedded cover of a batch to the artwork store
// before the metadata commit. Content addressing makes repeated writes harmless. A
// file whose cover can no longer be read keeps no artwork.
func (r *runner) stageCovers(ctx context.Context, batch []work) error {
	store := r.service.options.Artwork
	if store == nil {
		return nil
	}
	if r.staged == nil {
		r.staged = map[string]stagedCover{}
	}
	for _, p := range batch {
		hash := p.song.ArtworkHash
		if hash == "" || p.err != nil || p.missing {
			continue
		}
		if _, done := r.staged[hash]; done {
			continue
		}
		data, err := scanner.EmbeddedCover(p.path, hash)
		if err != nil {
			continue
		}
		if err := store.Put(ctx, "art_"+hash[:32], data); err != nil {
			return failure(err)
		}
		r.staged[hash] = stagedCover{size: len(data), contentType: http.DetectContentType(data)}
	}
	return nil
}

// attachCover references a track's embedded cover, and the album's when the album has
// none. The asset and descriptor are keyed by ArtworkId and written once per image, as
// importLocalFiles(artwork) writes them.
func (r *runner) attachCover(v *inventory, q *repository.CommitRequest, snap repository.Snapshot, wrote map[string]bool, tr *api.Track, hash string) {
	staged, ok := r.staged[hash]
	if hash == "" || !ok || tr.ArtworkId != nil {
		return
	}
	artID, assetID := "art_"+hash[:32], "ast_"+hash[:32]
	size := strconv.Itoa(staged.size)
	d := api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rend_" + hash[:32], AssetId: assetID, Kind: "original", Sha256: hash, ByteSize: size}}}
	if !wrote[artID] {
		wrote[artID] = true
		if _, exists := snap.Get(storage.ArtworkDescriptors, artID); !exists {
			put(q, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: hash, ByteSize: size, ContentType: staged.contentType})
			put(q, storage.ArtworkDescriptors, artID, d)
		}
	}
	tr.ArtworkId = &artID
	put(q, storage.ArtworkAssociations, tr.Id, api.ArtworkAssociation{ArtworkId: artID, Renditions: d.Renditions})
	if tr.AlbumId != nil {
		if a, ok := v.albums[*tr.AlbumId]; ok && a.ArtworkId == nil {
			a.ArtworkId = &artID
			v.albums[*tr.AlbumId] = a
		}
	}
}
