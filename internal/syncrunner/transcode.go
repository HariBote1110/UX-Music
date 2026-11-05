package syncrunner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
)

func (s *Service) pushEncoding(ctx context.Context, id string) (string, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return "", e
	}
	_, def, e := loadJob(snap, id)
	snap.Close()
	if e != nil {
		return "", e
	}
	var input jobInput
	var request api.RunSyncRequest
	if json.Unmarshal(raw(def.Input), &input) != nil || json.Unmarshal(input.Request, &request) != nil {
		return "", apicore.InternalError()
	}
	encoding := request.Body.Encoding
	if encoding.Format == "mp3" {
		if encoding.BitrateKbps == nil || *encoding.BitrateKbps == 320 {
			return "mp3_320", nil
		}
		return "", apicore.MediaFormatUnavailable()
	}
	if encoding.Format != "aac" {
		return "original", nil
	}
	bitrate := 256
	if encoding.BitrateKbps != nil {
		bitrate = *encoding.BitrateKbps
	}
	if bitrate != 128 && bitrate != 192 && bitrate != 256 && bitrate != 320 {
		return "", apicore.MediaFormatUnavailable()
	}
	return "aac_" + strconv.Itoa(bitrate), nil
}

// pushSource supports reference-imported local files as well as blob originals.
func (s *Service) pushSource(ctx context.Context, id string, tracks []*api.Track) (io.ReadSeekCloser, api.Asset, transcode.OpenSource, error) {
	open := func(ctx context.Context) (io.ReadSeekCloser, error) {
		f, _, e := s.options.Uploader.OpenAsset(ctx, id)
		return f, e
	}
	file, asset, e := s.options.Uploader.OpenAsset(ctx, id)
	if e == nil {
		return file, asset, open, nil
	}
	if len(tracks) == 0 {
		return nil, asset, nil, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, asset, nil, e
	}
	loc, ok, e := read[api.FileLocator](snap, storage.FileLocators, tracks[0].Id)
	snap.Close()
	if e != nil {
		return nil, asset, nil, e
	}
	if !ok {
		return nil, asset, nil, apicore.NotFound()
	}
	file, e = os.Open(loc.Path)
	if e != nil {
		return nil, asset, nil, e
	}
	hash := sha256.New()
	n, e := io.Copy(hash, &pushReader{ctx: ctx, Reader: file})
	if e != nil {
		file.Close()
		return nil, asset, nil, e
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	asset = api.Asset{AssetId: "ast_" + sum[:32], Sha256: sum, ByteSize: strconv.FormatInt(n, 10), ContentType: media.ContentType(loc.Path)}
	if id != "" && id != asset.AssetId {
		file.Close()
		return nil, asset, nil, apicore.PreconditionFailed()
	}
	if _, e = file.Seek(0, io.SeekStart); e != nil {
		file.Close()
		return nil, asset, nil, e
	}
	return file, asset, func(ctx context.Context) (io.ReadSeekCloser, error) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		return os.Open(loc.Path)
	}, nil
}

type pushReader struct {
	io.Reader
	ctx context.Context
}

func (r *pushReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.Reader.Read(b)
}
