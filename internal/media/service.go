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
		if ref.RenditionId != nil && *ref.RenditionId != "original" {
			return api.MediaResolution{}, apicore.NotFound()
		}
		if asset, f, _, err := s.openBlobAsset(ctx, ref.AssetId); err == nil {
			f.Close()
			return s.readyResolution(p, asset, req)
		}
		path, e = s.assetPath(ctx, ref.AssetId)
		if e != nil {
			return api.MediaResolution{}, e
		}
	default:
		return api.MediaResolution{}, apicore.InvalidRequest()
	}
	if !slices.Contains(req.Body.AcceptedProfiles, "original") {
		return unavailable("profile_not_accepted")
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
	if kind == "asset" {
		ref, _ := req.Body.Resource.AsAssetRef()
		if asset.AssetId != ref.AssetId {
			return api.MediaResolution{}, apicore.NotFound()
		}
	}
	return s.readyResolution(p, asset, req)
}
func (s *Service) resolveTrackBlob(ctx context.Context, p apicore.Principal, track api.Track, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	source, err := track.Source.AsFileTrackSource()
	if err != nil || source.AssetId == nil {
		return unavailable("file_missing")
	}
	asset, f, _, err := s.openBlobAsset(ctx, *source.AssetId)
	if err != nil {
		return unavailable("file_missing")
	}
	f.Close()
	return s.readyResolution(p, asset, req)
}
func (s *Service) readyResolution(p apicore.Principal, asset api.Asset, req api.ResolveMediaRequest) (api.MediaResolution, error) {
	if !slices.Contains(req.Body.AcceptedProfiles, "original") {
		return unavailable("profile_not_accepted")
	}
	l, e := s.issue(p, asset, req.Body.RenewLeaseId)
	if e != nil {
		return api.MediaResolution{}, e
	}
	r := api.MediaReady{Kind: "ready", AssetId: asset.AssetId, RenditionId: "original", ContentType: asset.ContentType, ByteSize: asset.ByteSize, Sha256: asset.Sha256, Etag: l.Etag, Lease: l, Profile: "original", Seekable: true}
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
