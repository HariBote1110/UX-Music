// Package phase3adapters composes the Phase 3 services without starting a server.
package phase3adapters

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/discservice"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/librarycatalog"
	"ux-music-sidecar/internal/libraryjobs"
	"ux-music-sidecar/internal/librarymetadata"
	"ux-music-sidecar/internal/loudnessjobs"
	"ux-music-sidecar/internal/lyricsservice"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/mediadownloads"
	"ux-music-sidecar/internal/mtpservice"
	"ux-music-sidecar/internal/officialyoutube"
	"ux-music-sidecar/internal/pairingservice"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/playlistservice"
	"ux-music-sidecar/internal/relayservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/syncprotocol"
	"ux-music-sidecar/internal/syncrunner"
	"ux-music-sidecar/internal/uploadservice"
	"ux-music-sidecar/pkg/cdrip"
	"ux-music-sidecar/pkg/normalize"
)

// EventPublisher receives committed runner notifications. H2 supplies its broker adapter.
type EventPublisher interface{ Notify(jobs.Notification) }
type Options struct {
	LibraryRoots          []string
	DiscHTTP              *http.Client
	Repository            repository.Repository
	Jobs                  *jobs.Service
	Clock                 func() time.Time
	DataDir               string
	NewTicker             func(time.Duration) Ticker
	Logger                *slog.Logger
	MTPBackend            mtpservice.MtpBackend
	DiscDrive             discservice.DiscBackend
	DiscMetadata          []discservice.MetadataSource
	FileDialog            platformservice.DialogPresenter
	YouTube               officialyoutube.MetadataProvider
	YouTubeAPIKey         func() string
	YouTubeHTTP           *http.Client
	Discoverer            deviceservice.Discoverer
	DevicePeers           deviceservice.PeerClient
	MediaPeers            mediadownloads.PeerMedia
	SyncPeers             syncrunner.PeerSync
	Network               deviceservice.NetworkProbe
	Interfaces            deviceservice.InterfaceLister
	Dependencies          platformservice.DependencyProbe
	RuntimeStats          platformservice.RuntimeStats
	Instance              platformservice.InstanceStatus
	Shutdown              platformservice.ShutdownController
	Visualisation         platformservice.VisualisationSource
	HostAudio, EmbedAudio relayservice.AudioTap
	RelayEncoder          relayservice.Encoder
	Headless              bool
	FreeSpace             func(context.Context) (int64, error)
	Scanner               libraryjobs.TagScanner
	Tags                  librarymetadata.TagIO
	Analyser              loudnessjobs.Analyser
	Encoder               loudnessjobs.Encoder
}

// Runtime is attached once, before serving requests or starting schedules.
type Runtime struct {
	Media         *media.Service
	MediaPort     application.MediaService
	Playback      application.PlaybackService
	EmbedPlayback officialyoutube.EmbedPlayback
	PlaybackGain  loudnessjobs.PlaybackGainReader
	Events        EventPublisher
	// Registrars return a function which detaches the callback and drains its calls.
	OnSessionClosed func(func(string)) func()
	OnSourceChanged func(func(string)) func()
}

type Composition struct {
	subjects                  map[string]struct{}
	options                   Options
	mu                        sync.RWMutex
	runtime                   Runtime
	attached, started, closed bool
	detach                    []func()
	lifetime                  context.Context
	peerRuns                  map[string]time.Time
	runAuto                   func(context.Context) error
	cancel                    context.CancelFunc
	wg                        sync.WaitGroup
	closeOnce                 sync.Once
	closeErr                  error
	blobs                     *uploadservice.FileBlobStore
	pinning                   *deviceservice.PinningClient
	secrets                   *pairingservice.FileSecretStore
	spool                     syncprotocol.SnapshotSpool
	host                      string
	uploadOptions             uploadservice.Options
	downloadOptions           mediadownloads.Options
	pairingOptions            pairingservice.Options
	deviceOptions             deviceservice.Options
	protocolOptions           syncprotocol.Options
	peerOptions               syncrunner.PeerClientOptions
	peerMediaOptions          mediadownloads.PeerOptions
	catalog                   *librarycatalog.Catalog
	libraryJobs               *libraryjobs.Service
	metadata                  *librarymetadata.Service
	loudness                  *loudnessjobs.Service
	lyrics                    *lyricsservice.Service
	playlist                  *playlistservice.Service
	pairing                   *pairingservice.Service
	device                    *deviceservice.Service
	youtube                   *officialyoutube.Service
	platform                  *platformservice.Service
	mtp                       *mtpservice.Service
	disc                      *discservice.Service
	upload                    *uploadservice.Service
	downloads                 *mediadownloads.Service
	relay                     *relayservice.Service
	protocol                  *syncprotocol.Service
	runner                    *syncrunner.Service
	libraryPort               *libraryPort
	platformPort              *platformPort
	mediaPort                 *mediaPort
	devicePort                *devicePort
	syncPort                  *syncPort
	pairingPort               *pairingPort
	uploadPort                *uploadPort
}

func New(ctx context.Context, o Options) (*Composition, error) {
	if o.Repository == nil || o.Jobs == nil || o.DataDir == "" {
		return nil, apicore.InvalidRequest()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.NewTicker == nil {
		o.NewTicker = newTicker
	}
	if err := os.MkdirAll(o.DataDir, 0700); err != nil {
		return nil, apicore.InternalError()
	}
	if o.FreeSpace == nil {
		o.FreeSpace = func(ctx context.Context) (int64, error) {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			var st syscall.Statfs_t
			if err := syscall.Statfs(o.DataDir, &st); err != nil {
				return 0, apicore.DependencyUnavailable()
			}
			return int64(st.Bavail) * int64(st.Bsize), nil
		}
	}
	c := &Composition{options: o, subjects: map[string]struct{}{}}
	c.blobs = uploadservice.NewFileBlobStore(filepath.Join(o.DataDir, "blobs"))
	c.pinning = deviceservice.NewPinningClient()
	var err error
	c.secrets, err = pairingservice.NewFileSecretStore(filepath.Join(o.DataDir, "secrets"))
	if err != nil {
		return nil, apicore.InternalError()
	}
	c.spool, err = syncprotocol.NewFileSnapshotSpool(filepath.Join(o.DataDir, "sync-snapshots"))
	if err != nil {
		return nil, apicore.InternalError()
	}
	hostID := func() string { return c.host }
	c.pairingOptions = pairingservice.Options{Repository: o.Repository, Clock: o.Clock, Secrets: c.secrets, Revoker: c, HostDeviceID: hostID, Network: o.Network}
	c.pairing = pairingservice.New(c.pairingOptions)
	if o.DevicePeers == nil {
		o.DevicePeers = c.pinning
	}
	if o.Discoverer == nil {
		o.Discoverer = deviceservice.MDNSDiscoverer{}
	}
	c.deviceOptions = deviceservice.Options{OnPeerReachable: c.peerReachable, Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Secrets: c.secrets, Peers: o.DevicePeers, Discoverer: o.Discoverer, Network: o.Network, Interfaces: o.Interfaces, HostDeviceID: hostID, TLSPin: func(ctx context.Context) (string, error) { _, pin, e := c.pairing.TLSIdentity(ctx); return pin, e }}
	c.device = deviceservice.New(c.deviceOptions)
	c.host, err = ensureHost(ctx, o.Repository)
	if err != nil {
		return nil, err
	}
	c.platform = platformservice.New(platformservice.Options{Repository: o.Repository, Clock: o.Clock, AppDataDirs: []string{o.DataDir}, LibraryRoots: o.LibraryRoots, RootsProvider: func(ctx context.Context) ([]string, error) { return libraryRoots(ctx, o.Repository) }, Headless: o.Headless && o.FileDialog == nil, Dialogs: o.FileDialog, Dependencies: o.Dependencies, Runtime: o.RuntimeStats, Playback: lateDiagnostics{c}, Visualisation: o.Visualisation, Instance: o.Instance, Shutdown: o.Shutdown})
	c.playlist = playlistservice.New(playlistservice.Options{Repository: o.Repository, Clock: o.Clock, Tracks: snapshotTracks{}})
	c.catalog = librarycatalog.New(librarycatalog.Options{Blobs: c.blobs, Repository: o.Repository, Clock: o.Clock, Playlists: playlistTracks{c.playlist}, Recommendations: c.playlist, ResolveGrant: directoryGrant{c.platform}.resolve})
	c.libraryJobs = libraryjobs.New(libraryjobs.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Grants: grantResolver{c.platform}, Scanner: o.Scanner, Artwork: artworkStore{c}})
	c.metadata = librarymetadata.New(librarymetadata.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Grants: grantResolver{c.platform}, Tags: o.Tags, Artwork: artworkStore{c}})
	ff := loudnessjobs.FFmpegAdapter{Normalizer: normalize.NewNormalizer("ffmpeg", "ffprobe")}
	if o.Analyser == nil {
		o.Analyser = ff
	}
	if o.Encoder == nil {
		o.Encoder = ff
	}
	c.loudness = loudnessjobs.New(loudnessjobs.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Grants: grantResolver{c.platform}, Analyser: o.Analyser, Encoder: o.Encoder, Playback: lateGain{c}})
	c.lyrics = lyricsservice.New(lyricsservice.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Files: lyricsFiles{c}, Assets: lyricsAssets{c}})
	if o.YouTube == nil {
		o.YouTube = &officialyoutube.HTTPProvider{Client: o.YouTubeHTTP, APIKey: o.YouTubeAPIKey}
	}
	c.youtube = officialyoutube.New(officialyoutube.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Provider: o.YouTube, Playlists: c.playlist, Playback: lateEmbed{c}})
	if o.MTPBackend == nil {
		o.MTPBackend = mtpservice.NewProductionBackend(nil)
	}
	c.mtp = mtpservice.New(mtpservice.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Backend: o.MTPBackend, Grants: grantResolver{c.platform}, Issuer: grantIssuer{c.platform}, Importer: c.libraryJobs})
	if o.DiscDrive == nil {
		o.DiscDrive = &discservice.RipperBackend{Ripper: cdrip.NewRipper("cdparanoia", "ffmpeg", o.DataDir)}
	}
	if o.DiscMetadata == nil {
		o.DiscMetadata = []discservice.MetadataSource{&discservice.HTTPMetadataSource{Provider: "musicbrainz", Client: o.DiscHTTP}, &discservice.HTTPMetadataSource{Provider: "vocadb", Client: o.DiscHTTP}}
	}
	c.disc, err = discservice.New(discservice.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Drives: o.DiscDrive, Metadata: o.DiscMetadata, Grants: grantResolver{c.platform}, Issuer: grantIssuer{c.platform}, Importer: c.libraryJobs, Artwork: c.metadata})
	if err != nil {
		return nil, err
	}
	c.uploadOptions = uploadservice.Options{Repository: o.Repository, Clock: o.Clock, Store: c.blobs, HostDeviceID: hostID, FreeSpace: o.FreeSpace}
	c.upload = uploadservice.New(c.uploadOptions)
	c.peerMediaOptions = mediadownloads.PeerOptions{Repository: o.Repository, Secrets: c.secrets, Client: c.pinning}
	if o.MediaPeers == nil {
		o.MediaPeers = mediadownloads.NewHTTPSPeerMedia(c.peerMediaOptions)
	}
	c.downloadOptions = mediadownloads.Options{Repository: o.Repository, Clock: o.Clock, Jobs: o.Jobs, Blobs: c.blobs, Peers: o.MediaPeers, Leases: lateLeases{c}, Sessions: queueReader{}, HostDeviceID: hostID, FreeSpace: o.FreeSpace}
	c.downloads = mediadownloads.New(c.downloadOptions)
	if o.RelayEncoder == nil {
		o.RelayEncoder = relayservice.FFmpegEncoder{Path: func() (string, error) { return exec.LookPath("ffmpeg") }}
	}
	c.relay = relayservice.New(relayservice.Options{Repository: o.Repository, Clock: o.Clock, Sessions: lateSessions{c}, Devices: pairedDevices{c}, HostAudio: o.HostAudio, EmbedAudio: o.EmbedAudio, Encoder: o.RelayEncoder, Headless: o.Headless})
	c.protocolOptions = syncprotocol.Options{Repository: o.Repository, Clock: o.Clock, HostDeviceID: hostID, Spool: c.spool, Assets: c.upload}
	c.protocol, err = syncprotocol.New(c.protocolOptions)
	if err != nil {
		c.relay.Close()
		return nil, err
	}
	c.peerOptions = syncrunner.PeerClientOptions{Repository: o.Repository, Secrets: c.secrets, Clock: o.Clock, Client: c.pinning}
	if o.SyncPeers == nil {
		o.SyncPeers = syncrunner.NewPeerClient(c.peerOptions)
	}
	c.runner = syncrunner.New(syncrunner.Options{Repository: o.Repository, Clock: o.Clock, Jobs: runnerJobs{Service: o.Jobs, c: c}, Protocol: c.protocol, Peers: o.SyncPeers, Downloader: c.downloads, Uploader: c.upload, HostDeviceID: hostID, FreeSpace: o.FreeSpace})
	c.runAuto = c.runner.RunAuto
	c.peerRuns = map[string]time.Time{}
	c.libraryPort = &libraryPort{c}
	c.platformPort = &platformPort{c}
	c.mediaPort = &mediaPort{c}
	c.devicePort = &devicePort{c}
	c.syncPort = &syncPort{c}
	c.pairingPort = &pairingPort{c}
	c.uploadPort = &uploadPort{c}
	return c, nil
}
func (c *Composition) current() Runtime { c.mu.RLock(); defer c.mu.RUnlock(); return c.runtime }
func (c *Composition) MediaOptions(base media.Options) media.Options {
	base.Blobs = c.blobs
	base.LegacyDir = c.options.DataDir
	base.LeaseGuard = c.downloads.WithLeaseGuard
	base.OnLocalRead = func(ctx context.Context, id string) {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.wg.Add(1)
		c.mu.Unlock()
		defer c.wg.Done()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := c.downloads.Touch(ctx, id); err != nil {
			c.logFailure("cacheTouch")
		}
	}
	return base
}
func (c *Composition) Attach(r Runtime) error {
	c.mu.Lock()
	if c.closed || c.started || c.attached || r.Media == nil {
		c.mu.Unlock()
		return apicore.PreconditionFailed()
	}
	if r.MediaPort == nil {
		r.MediaPort = r.Media
	}
	c.runtime = r
	c.attached = true
	// Attach and Close are serialised while the registrars install their callbacks.
	if r.OnSessionClosed != nil {
		c.detach = append(c.detach, r.OnSessionClosed(c.SessionClosed))
	}
	if r.OnSourceChanged != nil {
		c.detach = append(c.detach, r.OnSourceChanged(c.SourceChanged))
	}
	c.mu.Unlock()
	return nil
}
func (c *Composition) Ports() application.Deps {
	return application.Deps{Repository: c.options.Repository, Library: c.libraryPort, Playlist: c.playlist, Device: c.devicePort, Pairing: c.pairingPort, Media: c.mediaPort, Sync: c.syncPort, Platform: c.platformPort, Upload: c.uploadPort, Relay: c.relay}
}
func (c *Composition) CollectionResolver() playback.CollectionResolver { return c.catalog }
func (c *Composition) Pairing() *pairingservice.Service                { return c.pairing }
func (c *Composition) Uploads() *uploadservice.Service                 { return c.upload }
func (c *Composition) Relays() *relayservice.Service                   { return c.relay }
func (c *Composition) HostDeviceID() string                            { return c.host }
func (c *Composition) SessionClosed(id string)                         { c.relay.SessionClosed(id) }
func (c *Composition) SourceChanged(id string)                         { c.relay.SourceChanged(id) }
func (c *Composition) RevokeDevice(id string) {
	c.relay.RevokeSubject(id)
	if m := c.current().Media; m != nil {
		m.RevokeSubject(id)
	}
}
func (c *Composition) RevokeGeneration(id, generation string) {
	c.relay.RevokeGeneration(id, generation)
	if m := c.current().Media; m != nil {
		m.RevokeGeneration(id, generation)
	}
}
func (c *Composition) logFailure(task string) {
	c.options.Logger.Error("Phase 3 task failed", "task", task)
}
func (c *Composition) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		cancel := c.cancel
		detach := c.detach
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		for _, stop := range detach {
			if stop != nil {
				stop()
			}
		}
		c.wg.Wait()
		if m := c.current().Media; m != nil {
			for subject := range c.subjects {
				m.RevokeSubject(subject)
			}
		}
		c.closeErr = c.relay.Close()
	})
	return c.closeErr
}
