// Package media resolves local originals and owns short-lived media leases.
package media

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

// Inventory checks live filesystem availability rather than stored track flags.
type Inventory interface {
	LocalAudio(context.Context, api.TrackId, api.FileLocator) (bool, error)
}

// Blobs opens committed content-addressed originals without exposing paths.
type Blobs interface {
	OpenBlob(context.Context, string) (io.ReadSeekCloser, error)
	StatBlob(context.Context, string) (os.FileInfo, error)
}
type Options struct {
	Transcoder *transcode.Service
	Blobs      Blobs
	LeaseGuard func(context.Context, func() error) error
	// OnLocalRead runs asynchronously after a successfully read rendition closes.
	// Panics are isolated; a slow callback cannot delay the response.
	OnLocalRead  func(context.Context, string)
	Repository   repository.Repository
	Clock        func() time.Time
	Inventory    Inventory
	LeaseTTL     time.Duration
	SecretSource io.Reader
}
type cachedFile struct {
	size  int64
	mtime time.Time
	asset api.Asset
}
type Service struct {
	options Options
	// Serialise hashing and asset registration: concurrent resolves share one hash.
	filesMu  sync.Mutex
	files    map[string]cachedFile
	paths    map[string]string
	leasesMu sync.Mutex
	leases   map[string]*lease
	secrets  map[string]*lease
	serial   uint64
}

func New(o Options) *Service {
	if o.Transcoder == nil {
		o.Transcoder = transcode.FromRepository(o.Repository)
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.LeaseTTL <= 0 {
		o.LeaseTTL = 5 * time.Minute
	}
	if o.SecretSource == nil {
		o.SecretSource = rand.Reader
	}
	if o.Inventory == nil {
		o.Inventory = localInventory{}
	}
	return &Service{options: o, files: map[string]cachedFile{}, paths: map[string]string{}, leases: map[string]*lease{}, secrets: map[string]*lease{}}
}

type localInventory struct{}

func (localInventory) LocalAudio(ctx context.Context, _ api.TrackId, l api.FileLocator) (bool, error) {
	if e := ctx.Err(); e != nil {
		return false, e
	}
	f, e := os.Open(l.Path)
	if e != nil {
		return false, nil
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return false, e
	}
	if !st.Mode().IsRegular() {
		return false, nil
	}
	var b [1]byte
	_, e = f.Read(b[:])
	return e == nil || e == io.EOF, nil
}
func (s *Service) get(ctx context.Context, collection, id string, out any) error {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return e
	}
	defer snap.Close()
	b, ok := snap.Get(collection, id)
	if e = snap.Err(); e != nil {
		return e
	}
	if !ok {
		return apicore.NotFound()
	}
	return json.Unmarshal(b, out)
}
func unavailable(reason string) (api.MediaResolution, error) {
	var r api.MediaResolution
	e := r.FromMediaUnavailable(api.MediaUnavailable{Kind: "unavailable", Reason: reason})
	return r, e
}
func (s *Service) subject(ctx context.Context, p apicore.Principal) (apicore.Principal, error) {
	if p.Kind != apicore.Local && p.Kind != apicore.Device {
		return p, apicore.Unauthenticated()
	}
	if p.Kind == apicore.Local {
		var local api.LocalIdentity
		e := s.get(ctx, storage.LocalIdentity, storage.SingletonID, &local)
		if e != nil {
			var a *apicore.APIError
			if !errors.As(e, &a) || a.Code != "not_found" {
				return p, e
			}
		}
		p.DeviceID = local.DeviceId
		if p.DeviceID == "" {
			p.DeviceID = "local"
		}
	}
	if p.CredentialGeneration == "" {
		p.CredentialGeneration = "0"
	}
	return p, nil
}
func (s *Service) ResolveMedia(ctx context.Context, caller application.Caller, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	if s.options.LeaseGuard == nil {
		return s.resolveMedia(ctx, caller, req)
	}
	var result api.MediaResolution
	err := s.options.LeaseGuard(ctx, func() error {
		var err error
		result, err = s.resolveMedia(ctx, caller, req)
		return err
	})
	if err != nil {
		// A guard may reject the operation after invoking its callback.
		if ready, decodeErr := result.AsMediaReady(); decodeErr == nil && ready.Kind == "ready" {
			s.leasesMu.Lock()
			if issued := s.leases[ready.Lease.LeaseId]; issued != nil {
				issued.stopLocked()
				delete(s.secrets, issued.secret)
				delete(s.leases, ready.Lease.LeaseId)
			}
			s.leasesMu.Unlock()
		}
		return api.MediaResolution{}, err
	}
	return result, nil
}
func (s *Service) resolveMedia(ctx context.Context, caller application.Caller, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	p, e := s.subject(ctx, caller.Principal)
	if e != nil {
		return api.MediaResolution{}, e
	}
	// Validate renewal ownership before inspecting a potentially different resource.
	if req.Body.RenewLeaseId != nil {
		if e = s.checkRenewal(*req.Body.RenewLeaseId, p, "", ""); e != nil {
			return api.MediaResolution{}, e
		}
	}
	kind, e := req.Body.Resource.Discriminator()
	if e != nil {
		return api.MediaResolution{}, apicore.InvalidRequest()
	}
	var path string
	switch kind {
	case "track":
		ref, e := req.Body.Resource.AsTrackMediaRef()
		if e != nil {
			return api.MediaResolution{}, apicore.InvalidRequest()
		}
		var track api.Track
		if e = s.get(ctx, storage.Tracks, ref.TrackId, &track); e != nil {
			return api.MediaResolution{}, e
		}
		source, _ := track.Source.Discriminator()
		if source == "youtube" {
			return unavailable("official_player_required")
		}
		var locator api.FileLocator
		if e = s.get(ctx, storage.FileLocators, ref.TrackId, &locator); e != nil {
			var a *apicore.APIError
			if errors.As(e, &a) && a.Code == "not_found" {
				return s.resolveTrackBlob(ctx, p, track, req)
			}
			return api.MediaResolution{}, e
		}
		available, e := s.options.Inventory.LocalAudio(ctx, ref.TrackId, locator)
		if e != nil {
			return api.MediaResolution{}, e
		}
		if !available {
			return s.resolveTrackBlob(ctx, p, track, req)
		}
		path = locator.Path
	case "asset":
		ref, e := req.Body.Resource.AsAssetRef()
		if e != nil {
			return api.MediaResolution{}, apicore.InvalidRequest()
		}
		if ref.RenditionId != nil {
			req.Body.AcceptedProfiles = []string{*ref.RenditionId}
		}
		return s.resolveAsset(ctx, p, req, ref.AssetId)
	case "artwork":
		ref, e := req.Body.Resource.AsArtworkRef()
		if e != nil {
			return api.MediaResolution{}, apicore.InvalidRequest()
		}
		assetID, e := s.artworkAsset(ctx, ref.ArtworkId)
		if e != nil {
			return api.MediaResolution{}, e
		}
		return s.resolveAsset(ctx, p, req, assetID)
	default:
		return api.MediaResolution{}, apicore.InvalidRequest()
	}
	f, e := os.Open(path)
	if e != nil {
		return unavailable("file_missing")
	}
	defer f.Close()
	asset, _, e := s.identify(ctx, path, f)
	if e != nil {
		return api.MediaResolution{}, e
	}
	return s.profileResolution(ctx, p, asset, req)
}

// resolveAsset answers a stored asset. An asset resource and the original of an
// artwork both go through here, so they resolve identically.
func (s *Service) resolveAsset(ctx context.Context, p apicore.Principal, req api.ResolveMediaRequest, assetID string) (api.MediaResolution, error) {
	if !slices.Contains(req.Body.AcceptedProfiles, "original") && s.options.Transcoder != nil {
		var a api.Asset
		if e := s.get(ctx, storage.Assets, assetID, &a); e == nil {
			return s.profileResolution(ctx, p, a, req)
		}
	}
	if asset, f, _, err := s.openBlobAsset(ctx, assetID); err == nil {
		f.Close()
		return s.profileResolution(ctx, p, asset, req)
	}
	path, e := s.assetPath(ctx, assetID)
	if e != nil {
		return api.MediaResolution{}, e
	}
	f, e := os.Open(path)
	if e != nil {
		return unavailable("file_missing")
	}
	defer f.Close()
	asset, _, e := s.identify(ctx, path, f)
	if e != nil {
		return api.MediaResolution{}, e
	}
	if asset.AssetId != assetID {
		return api.MediaResolution{}, apicore.NotFound()
	}
	return s.profileResolution(ctx, p, asset, req)
}

// artworkAsset returns the stored original asset of an artwork. Imported artworks
// keep their descriptor under the ArtworkId. Migrated artworks key it by track ID,
// so a miss falls back to matching each descriptor's own ArtworkId.
func (s *Service) artworkAsset(ctx context.Context, artworkID string) (string, error) {
	var d api.ArtworkDescriptor
	if e := s.get(ctx, storage.ArtworkDescriptors, artworkID, &d); e != nil {
		var a *apicore.APIError
		if !errors.As(e, &a) || a.Code != "not_found" {
			return "", e
		}
		var err error
		if d, err = s.scanArtworkDescriptor(ctx, artworkID); err != nil {
			return "", err
		}
	}
	for _, r := range d.Renditions {
		if r.Kind == "original" {
			return r.AssetId, nil
		}
	}
	return "", apicore.NotFound()
}

func (s *Service) scanArtworkDescriptor(ctx context.Context, artworkID string) (api.ArtworkDescriptor, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.ArtworkDescriptor{}, e
	}
	defer snap.Close()
	after := ""
	for {
		rows, next := snap.List(storage.ArtworkDescriptors, repository.ListOptions{After: after, Limit: 256})
		for _, row := range rows {
			var d api.ArtworkDescriptor
			if e = json.Unmarshal(row.Value, &d); e != nil {
				return api.ArtworkDescriptor{}, e
			}
			if d.ArtworkId == artworkID {
				return d, snap.Err()
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	if e = snap.Err(); e != nil {
		return api.ArtworkDescriptor{}, e
	}
	return api.ArtworkDescriptor{}, apicore.NotFound()
}
func (s *Service) resolveTrackBlob(ctx context.Context, p apicore.Principal, track api.Track, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	source, err := track.Source.AsFileTrackSource()
	if err != nil {
		return unavailable("file_missing")
	}
	if source.AssetId == nil {
		var a api.Asset
		if e := s.get(ctx, uploadservice.TrackSourceCollection, track.Id, &a); e != nil {
			return unavailable("file_missing")
		}
		source.AssetId = &a.AssetId
	}
	if !slices.Contains(req.Body.AcceptedProfiles, "original") && s.options.Transcoder != nil {
		var a api.Asset
		if e := s.get(ctx, storage.Assets, *source.AssetId, &a); e == nil {
			return s.profileResolution(ctx, p, a, req)
		}
	}
	asset, f, _, err := s.openBlobAsset(ctx, *source.AssetId)
	if err != nil {
		return unavailable("file_missing")
	}
	f.Close()
	return s.profileResolution(ctx, p, asset, req)
}
func (s *Service) readyResolution(p apicore.Principal, asset api.Asset, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	return s.readyProfile(p, asset, "original", req)
}
func (s *Service) readyProfile(p apicore.Principal, asset api.Asset, profile string, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	l, e := s.issueProfile(p, asset, profile, req.Body.RenewLeaseId)
	if e != nil {
		return api.MediaResolution{}, e
	}
	r := api.MediaReady{Kind: "ready", AssetId: asset.AssetId, RenditionId: profile, ContentType: asset.ContentType, ByteSize: asset.ByteSize, Sha256: asset.Sha256, Etag: l.Etag, Lease: l, Profile: profile, Seekable: true}
	var result api.MediaResolution
	e = result.FromMediaReady(r)
	return result, e
}

func (s *Service) ReadMedia(ctx context.Context, caller application.Caller, in api.ReadMediaRequest) (api.MediaHeaders, error) {
	b, e := json.Marshal(in)
	if e != nil {
		return api.MediaHeaders{}, e
	}
	req := &apicore.Request{OperationID: "readMedia", Principal: caller.Principal, Input: b}
	if _, e = s.subject(ctx, caller.Principal); e != nil {
		return api.MediaHeaders{}, e
	}
	opened, e := s.Open(ctx, req)
	if e != nil {
		return api.MediaHeaders{}, e
	}
	defer opened.Close()
	size, e := opened.Content.Seek(0, io.SeekEnd)
	if e != nil {
		return api.MediaHeaders{}, e
	}
	return api.MediaHeaders{Etag: opened.ETag, ContentLength: strconv.FormatInt(size, 10), ContentType: opened.ContentType, AcceptRanges: "bytes"}, nil
}
func (s *Service) InspectMedia(ctx context.Context, c application.Caller, in api.InspectMediaRequest) (api.MediaHeaders, error) {
	r := api.ReadMediaRequest{Path: api.ReadMediaPath{Id: in.Path.Id, RenditionId: in.Path.RenditionId}}
	if in.Query != nil {
		r.Query = &api.ReadMediaQuery{Lease: in.Query.Lease}
	}
	return s.ReadMedia(ctx, c, r)
}

func (s *Service) profileResolution(ctx context.Context, p apicore.Principal, asset api.Asset, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	if slices.Contains(req.Body.AcceptedProfiles, "original") {
		return s.readyProfile(p, asset, "original", req)
	}
	if s.options.Transcoder != nil {
		for _, profile := range req.Body.AcceptedProfiles {
			if cached, e := s.options.Transcoder.Cached(ctx, asset, profile); e == nil {
				cached.AssetId = asset.AssetId
				return s.readyProfile(p, cached, profile, req)
			}
		}
	}
	for _, profile := range req.Body.AcceptedProfiles {
		if profile != "aac_128" && profile != "aac_192" && profile != "aac_256" && profile != "aac_320" && profile != "mp3_320" {
			continue
		}
		if s.options.Transcoder == nil {
			return unavailable("transcoder_unavailable")
		}
		result, e := s.options.Transcoder.Resolve(ctx, p, asset, profile, func(ctx context.Context) (io.ReadSeekCloser, error) {
			if _, f, _, e := s.openBlobAsset(ctx, asset.AssetId); e == nil {
				return f, nil
			}
			path, e := s.assetPath(ctx, asset.AssetId)
			if e != nil {
				return nil, e
			}
			return os.Open(path)
		})
		if e != nil {
			return api.MediaResolution{}, e
		}
		if result.Reason != "" {
			return unavailable(result.Reason)
		}
		if result.Ready != nil {
			a := *result.Ready
			a.AssetId = asset.AssetId
			return s.readyProfile(p, a, profile, req)
		}
		var out api.MediaResolution
		e = out.FromMediaPreparing(api.MediaPreparing{Kind: "preparing", JobId: result.JobID})
		return out, e
	}
	return unavailable("profile_not_accepted")
}
