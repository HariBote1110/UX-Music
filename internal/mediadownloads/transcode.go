package mediadownloads

import (
	"context"
	"io"
	"os"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

type profileResolver interface {
	ResolveProfile(context.Context, string, string, string) (api.MediaReady, error)
}

func (s *Service) resolvePeer(ctx context.Context, device, track, profile string) (api.MediaReady, error) {
	if s.o.Peers == nil {
		return api.MediaReady{}, apicore.DependencyUnavailable()
	}
	if peer, ok := s.o.Peers.(profileResolver); ok {
		return peer.ResolveProfile(ctx, device, track, profile)
	}
	if profile != "original" {
		return api.MediaReady{}, apicore.MediaFormatUnavailable()
	}
	return s.o.Peers.Resolve(ctx, device, track)
}
func (s *Service) prepareAAC(ctx context.Context, id string, pin bool, profile string) prepared {
	p := prepared{track: id}
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		p.err = e
		return p
	}
	track, ok, e := read[api.Track](snap, storage.Tracks, id)
	if e != nil || !ok {
		snap.Close()
		p.err = apicore.NotFound()
		return p
	}
	source, e := track.Source.AsFileTrackSource()
	if e != nil {
		snap.Close()
		p.err = apicore.MediaFormatUnavailable()
		return p
	}
	loc, local, e := read[api.FileLocator](snap, storage.FileLocators, id)
	if e != nil {
		snap.Close()
		p.err = e
		return p
	}
	var asset api.Asset
	var open transcode.OpenSource
	if local {
		snap.Close()
		// Original preparation identifies local content without copying or changing it.
		orig := s.prepareProfile(ctx, id, pin, ptr("original"))
		if orig.err != nil {
			return orig
		}
		asset = orig.asset
		open = func(context.Context) (io.ReadSeekCloser, error) { return os.Open(loc.Path) }
	} else {
		if source.AssetId == nil {
			a, ok, e := read[api.Asset](snap, uploadservice.TrackSourceCollection, id)
			if e != nil {
				snap.Close()
				p.err = e
				return p
			}
			if ok {
				source.AssetId = &a.AssetId
			}
		}
		if source.AssetId != nil {
			asset, ok, e = read[api.Asset](snap, storage.Assets, *source.AssetId)
			if e == nil && ok {
				if s.o.Transcoder != nil {
					if a, e := s.o.Transcoder.Cached(ctx, asset, profile); e == nil {
						snap.Close()
						p.asset = a
						p.track = ""
						p.entry = &api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, Pinned: pin, LastAccessedAt: s.o.Clock(), State: "ready"}
						return p
					}
				}
				if path, err := s.o.Blobs.BlobPath(ctx, asset.Sha256); err == nil {
					open = func(context.Context) (io.ReadSeekCloser, error) { return os.Open(path) }
				}
			}
		}
		if open == nil {
			provenance, remote, e := read[api.ReplicaProvenance](snap, storage.ReplicaProvenance, id)
			policy, pe := settings(snap)
			u, ue := used(snap)
			snap.Close()
			if e != nil || pe != nil || ue != nil {
				p.err = apicore.InternalError()
				return p
			}
			if !remote || provenance.Quarantined != nil && *provenance.Quarantined || s.o.Peers == nil {
				p.err = apicore.NotFound()
				return p
			}
			return s.downloadRemote(ctx, p, pin, provenance, policy, u, profile)
		}
		snap.Close()
	}
	if s.o.Transcoder == nil {
		p.err = apicore.DependencyUnavailable()
		return p
	}
	owner := apicore.LocalPrincipal()
	owner.DeviceID = s.o.HostDeviceID()
	a, e := s.o.Transcoder.Ensure(ctx, owner, asset, profile, open)
	if e != nil {
		p.err = failure(e)
		return p
	}
	p.asset = a
	p.track = "" // A rendition must not replace the local source identity.
	p.entry = &api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, Pinned: pin, LastAccessedAt: s.o.Clock(), State: "ready"}
	return p
}

// A rendition needs its source descriptor even after the original bytes expire.
func renditionSourceReferenced(snap repository.Snapshot, id string) (bool, error) {
	aliases, e := transcode.RenditionSources(snap)
	if e != nil {
		return false, e
	}
	for _, sources := range aliases {
		for _, source := range sources {
			if source == id {
				return true, nil
			}
		}
	}
	return false, nil
}
