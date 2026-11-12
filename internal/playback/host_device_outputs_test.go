package playback

import (
	"context"
	"errors"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

// hostOutputRecorder records the host player selections and preference writes
// that SetPlaybackOutput requests through its options.
type hostOutputRecorder struct {
	selected  []string
	persisted []string
	selectErr error
}

func installHostOutputRecorder(c *Core) *hostOutputRecorder {
	r := &hostOutputRecorder{}
	c.options.HostOutputSelect = func(name string) error {
		r.selected = append(r.selected, name)
		return r.selectErr
	}
	c.options.PersistPreferredOutput = func(_ context.Context, outputID string) error {
		r.persisted = append(r.persisted, outputID)
		return nil
	}
	return r
}

func observeHostDevices(t *testing.T, f *fixture, names ...string) {
	t.Helper()
	state := HostOutputState{DeviceFingerprint: strings.Join(names, "\x00"), DefaultName: names[0], Available: true}
	if err := f.c.ObserveHostOutputs(f.ctx, state); err != nil {
		t.Fatal(err)
	}
}

func setPlaybackOutput(f *fixture, s api.PlaybackSession, output string) (api.PlaybackSession, error) {
	return f.c.SetPlaybackOutput(f.ctx, f.call(), api.SetPlaybackOutputRequest{Path: api.SetPlaybackOutputPath{Id: s.SessionId}, Body: api.PlaybackOutputSet{ExpectedRevision: s.Revision, OutputId: api.OutputId(output)}})
}

func isAPIError(err error, code string) bool {
	var apiErr *apicore.APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

func TestListOutputsHostDeviceOutputPerPhysicalDevice(t *testing.T) {
	f := setup(t)
	// The duplicate name is the same physical device reported twice; only the first is listed.
	observeHostDevices(t, f, "Built-in", "USB", "Built-in")

	page, err := f.c.ListOutputs(f.ctx, f.call(), api.ListOutputsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]api.Output{}
	for _, o := range page.Items {
		byID[string(o.OutputId)] = o
	}
	if !byID["hostAudio"].IsDefault || byID["hostAudio"].Kind != "hostAudio" {
		t.Fatalf("hostAudio output changed: %+v", byID["hostAudio"])
	}
	for _, name := range []string{"Built-in", "USB"} {
		o, ok := byID["hostDevice/"+name]
		if !ok {
			t.Fatalf("missing hostDevice/%s in %v", name, byID)
		}
		if o.Kind != "hostDevice" || o.DisplayName != name || o.TargetDeviceId != "dev_host" || o.IsDefault || o.Availability != "available" {
			t.Fatalf("hostDevice/%s = %+v", name, o)
		}
		if len(o.Capabilities) != 1 || o.Capabilities[0] != "playback" {
			t.Fatalf("hostDevice/%s capabilities = %v", name, o.Capabilities)
		}
	}
	if n := len(byID); n != 3 {
		t.Fatalf("listed %d outputs, want hostAudio plus two hostDevice entries", n)
	}
}

func TestSetPlaybackOutputHostDeviceSelectsByNameAndPersists(t *testing.T) {
	f := setup(t)
	observeHostDevices(t, f, "Built-in", "USB")
	rec := installHostOutputRecorder(f.c)
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = f.get(s.SessionId)

	if _, err := setPlaybackOutput(f, s, "hostDevice/USB"); err != nil {
		t.Fatal(err)
	}
	if len(rec.selected) != 1 || rec.selected[0] != "USB" {
		t.Fatalf("selected = %v, want [USB]", rec.selected)
	}
	if len(rec.persisted) != 1 || rec.persisted[0] != "hostDevice/USB" {
		t.Fatalf("persisted = %v, want [hostDevice/USB]", rec.persisted)
	}
}

func TestSetPlaybackOutputHostAudioFollowsDefaultAndPersists(t *testing.T) {
	f := setup(t)
	observeHostDevices(t, f, "Built-in", "USB")
	rec := installHostOutputRecorder(f.c)
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = f.get(s.SessionId)

	if _, err := setPlaybackOutput(f, s, "hostAudio"); err != nil {
		t.Fatal(err)
	}
	if len(rec.selected) != 1 || rec.selected[0] != "" {
		t.Fatalf("selected = %q, want the empty name that follows the default", rec.selected)
	}
	if len(rec.persisted) != 1 || rec.persisted[0] != "hostAudio" {
		t.Fatalf("persisted = %v, want [hostAudio]", rec.persisted)
	}
}

func TestSetPlaybackOutputUnknownHostDeviceIsNotFound(t *testing.T) {
	f := setup(t)
	observeHostDevices(t, f, "Built-in")
	rec := installHostOutputRecorder(f.c)
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = f.get(s.SessionId)

	if _, err := setPlaybackOutput(f, s, "hostDevice/Missing"); !isAPIError(err, "not_found") {
		t.Fatalf("error = %v, want not_found", err)
	}
	if len(rec.selected) != 0 || len(rec.persisted) != 0 {
		t.Fatalf("unknown output reached the player (%v) or the preference (%v)", rec.selected, rec.persisted)
	}
}

func TestSetPlaybackOutputFailedSelectionDoesNotPersist(t *testing.T) {
	f := setup(t)
	observeHostDevices(t, f, "USB")
	rec := installHostOutputRecorder(f.c)
	rec.selectErr = errors.New("device busy")
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = f.get(s.SessionId)

	if _, err := setPlaybackOutput(f, s, "hostDevice/USB"); err == nil {
		t.Fatal("expected the selection failure to be returned")
	}
	if len(rec.persisted) != 0 {
		t.Fatalf("failed selection persisted %v", rec.persisted)
	}
}

func TestPlaybackSessionOutputIdReflectsPreferredHostDevice(t *testing.T) {
	cases := []struct {
		name, preference, want string
	}{
		{"present device", "hostDevice/USB", "hostDevice/USB"},
		{"absent device follows the default", "hostDevice/Gone", "hostAudio"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			observeHostDevices(t, f, "Built-in", "USB")
			f.put(storage.Settings, storage.SingletonID, api.Settings{Revision: "1", Platform: api.PlatformSettings{HiddenOutputIds: []string{}, PreferredOutputId: ptr(api.OutputId(tc.preference))}})

			s := f.playing()
			got := f.get(s.SessionId)
			if got.OutputId == nil || string(*got.OutputId) != tc.want {
				t.Fatalf("outputId = %v, want %s", got.OutputId, tc.want)
			}
		})
	}
}
