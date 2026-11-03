package phase3adapters

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/discservice"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/mediadownloads"
	"ux-music-sidecar/internal/mtpservice"
	"ux-music-sidecar/internal/officialyoutube"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/syncrunner"
)

func fixture(t *testing.T) *Composition { return fixtureRuntime(t, Runtime{}) }
func fixtureRuntime(t *testing.T, runtime Runtime, configure ...func(*Options)) *Composition {
	t.Helper()
	dir := t.TempDir()
	repo, err := repository.Open(filepath.Join(dir, "repository"), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	j, err := jobs.New(repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.Close)
	// Unused external ports panic on accidental calls instead of touching hardware or the network.
	options := Options{Repository: repo, Jobs: j, DataDir: dir,
		MTPBackend:   struct{ mtpservice.MtpBackend }{},
		DiscDrive:    struct{ discservice.DiscBackend }{},
		DiscMetadata: []discservice.MetadataSource{},
		YouTube: struct {
			officialyoutube.MetadataProvider
		}{},
		FileDialog: struct {
			platformservice.DialogPresenter
		}{},
		Discoverer: struct{ deviceservice.Discoverer }{},
		Network:    struct{ deviceservice.NetworkProbe }{},
		Interfaces: struct{ deviceservice.InterfaceLister }{},
		MediaPeers: struct{ mediadownloads.PeerMedia }{},
		SyncPeers:  struct{ syncrunner.PeerSync }{},
		Dependencies: struct {
			platformservice.DependencyProbe
		}{},
		RuntimeStats: struct{ platformservice.RuntimeStats }{},
	}
	for _, apply := range configure {
		apply(&options)
	}
	c, err := New(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	m := media.New(c.MediaOptions(media.Options{Repository: repo}))
	runtime.Media = m
	if err := c.Attach(runtime); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompositionPortsComplete(t *testing.T) {
	c := fixtureRuntime(t, Runtime{}, func(o *Options) { o.DevicePeers = struct{ deviceservice.PeerClient }{} })
	deps := c.Ports()
	if deps.Library == nil || deps.Playlist == nil || deps.Device == nil || deps.Pairing == nil || deps.Media == nil || deps.Sync == nil || deps.Platform == nil || deps.Upload == nil || deps.Relay == nil {
		t.Fatal("incomplete composition")
	}
	if deps.Jobs != nil || deps.Events != nil || deps.Playback != nil || deps.Offline != nil || deps.Settings != nil {
		t.Fatal("runtime ports must be left to the server")
	}
	f := application.New(deps)
	runtimeOperations := map[string]bool{}
	for _, typ := range []reflect.Type{
		reflect.TypeOf((*application.PlaybackService)(nil)).Elem(),
		reflect.TypeOf((*application.OfflineService)(nil)).Elem(),
		reflect.TypeOf((*application.JobService)(nil)).Elem(),
		reflect.TypeOf((*application.EventService)(nil)).Elem(),
		reflect.TypeOf((*application.SettingsService)(nil)).Elem(),
	} {
		for i := 0; i < typ.NumMethod(); i++ {
			name := typ.Method(i).Name
			runtimeOperations[strings.ToLower(name[:1])+name[1:]] = true
		}
	}
	ports := []any{deps.Library, deps.Playlist, deps.Device, deps.Pairing, deps.Media, deps.Sync, deps.Platform, deps.Upload, deps.Relay}
	for _, op := range registry.Operations {
		if op.ID == "getCapabilities" || op.ID == "readMedia" || op.ID == "subscribeEvents" {
			continue
		}
		available, reason := f.OperationAvailability(op.ID)
		if runtimeOperations[op.ID] {
			if available || reason != "missingService" {
				t.Errorf("runtime operation %s: %v %s", op.ID, available, reason)
			}
			continue
		}
		method := strings.ToUpper(op.ID[:1]) + op.ID[1:]
		found := false
		for _, port := range ports {
			if _, ok := reflect.TypeOf(port).MethodByName(method); ok {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing composed port method: %s", method)
		}
		if !available && reason != "streamBodyRequired" {
			t.Errorf("unexpected unavailability %s: %s", op.ID, reason)
		}
	}
}

func TestSharedResources(t *testing.T) {
	c := fixture(t)
	opts := c.MediaOptions(media.Options{})
	if opts.Blobs != c.blobs {
		t.Fatal("media must use the shared blob store")
	}
	if c.uploadOptions.Store != c.blobs || c.downloadOptions.Blobs != c.blobs {
		t.Fatal("duplicate blob stores")
	}
	if c.pairingOptions.Secrets != c.secrets || c.deviceOptions.Secrets != c.secrets || c.peerOptions.Secrets != c.secrets || c.peerMediaOptions.Secrets != c.secrets {
		t.Fatal("duplicate secret stores")
	}
	if c.deviceOptions.Peers != c.pinning {
		t.Fatal("duplicate device pinning client")
	}
	if c.peerOptions.Client != c.pinning || c.peerMediaOptions.Client != c.pinning {
		t.Fatal("duplicate peer pinning client")
	}
	if c.protocolOptions.Spool != c.spool {
		t.Fatal("duplicate snapshot spool")
	}
	if err := c.secrets.Put("test_secret", []byte("test")); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(filepath.Join(c.options.DataDir, "secrets", "test_secret"))
	if err != nil || fileInfo.Mode().Perm() != 0600 {
		t.Fatalf("secret file permissions: %v %v", fileInfo, err)
	}
	info, err := os.Stat(filepath.Join(c.options.DataDir, "secrets"))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("secret directory permissions: %v %v", info, err)
	}
}

func TestCompositeAvailability(t *testing.T) {
	c := fixture(t)
	c.mu.Lock()
	c.runtime.MediaPort = &unavailableMedia{reason: "testBackend"}
	c.mu.Unlock()
	for _, op := range []string{"resolveMedia", "inspectMedia"} {
		ok, reason := c.mediaPort.OperationAvailability(op)
		if ok || reason != "testBackend" {
			t.Fatalf("%s: %v %s", op, ok, reason)
		}
	}
	for _, op := range []string{"getCache", "getTrack", "listMtpDevices"} {
		var a application.Availability
		switch op {
		case "getCache":
			a = c.mediaPort
		case "getTrack":
			a = c.libraryPort
		default:
			a = c.platformPort
		}
		if ok, reason := a.OperationAvailability(op); !ok {
			t.Fatalf("unrelated operation %s: %s", op, reason)
		}
	}
}

type unavailableMedia struct {
	application.MediaService
	reason string
}

func (p *unavailableMedia) OperationAvailability(string) (bool, string) { return false, p.reason }
