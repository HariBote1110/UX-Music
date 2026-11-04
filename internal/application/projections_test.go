package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestTrackAvailabilityStates(t *testing.T) {
	jobID := apitypes.JobId("download")
	for _, tc := range []struct {
		name, state                      string
		inventory                        TrackInventory
		removeLocator, youtube, playable bool
	}{
		{name: "local", state: "local", inventory: TrackInventory{LocalAudio: true}, playable: true},
		{name: "remote", state: "remote", inventory: TrackInventory{RemoteDeviceIDs: []apitypes.DeviceId{"dev_replica"}}, playable: true},
		{name: "missing", state: "unavailable"},
		{name: "cachedBlob", state: "local", inventory: TrackInventory{LocalAudio: true, AssetID: ptrProjection("asset")}, removeLocator: true, playable: true},
		{name: "missingLocator", state: "unavailable", inventory: TrackInventory{LocalAudio: true}, removeLocator: true},
		{name: "downloading", state: "downloading", inventory: TrackInventory{DownloadJobID: &jobID}},
		{name: "youtube", state: "officialPlayerRequired", inventory: TrackInventory{LocalAudio: true}, youtube: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, d, p := setup(t)
			p.inventory = &tc.inventory
			var changes []repository.EntityChange
			if tc.removeLocator {
				changes = append(changes, repository.EntityChange{Collection: storage.FileLocators, ID: "x", Delete: true})
			}
			if tc.youtube {
				track := dto[apitypes.Track]("Track")
				if err := json.Unmarshal(fixture("YouTubeTrackSource"), &track.Source); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(track)
				if err != nil {
					t.Fatal(err)
				}
				changes = append(changes, repository.EntityChange{Collection: storage.Tracks, ID: "x", Value: raw})
			}
			if len(changes) > 0 {
				if _, err := p.repo.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: "1", Entities: changes}); err != nil {
					t.Fatal(err)
				}
			}
			r, e := invoke(d, "getTrack", json.RawMessage(`{"path":{"id":"x"}}`), registry.Bridge)
			if e != nil {
				t.Fatal(e)
			}
			a := r.Body.(apitypes.Track).Availability
			if string(a.State) != tc.state || a.Playable != tc.playable {
				t.Fatalf("availability=%+v", a)
			}
		})
	}
}

func TestCapabilityAdvertisement(t *testing.T) {
	_, d, p := setup(t, func(deps *Deps) { deps.Relay = nil })
	p.reason = "missingPlatform"
	r, e := invoke(d, "getCapabilities", json.RawMessage(`{}`), registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	found := map[string]bool{}
	for _, op := range r.Body.(apitypes.Capabilities).Operations {
		id := string(op.OperationId)
		if op.UnavailableReason != nil {
			raw, _ := json.Marshal(op.UnavailableReason.Details)
			if strings.Contains(string(raw), "notImplemented") {
				t.Fatalf("unrouted operation: %s", id)
			}
		}
		if id != "getTrack" && id != "listRelays" {
			continue
		}
		found[id] = true
		if op.Available || op.UnavailableReason == nil {
			t.Fatal(op)
		}
		raw, _ := json.Marshal(op.UnavailableReason.Details)
		want := "missingPlatform"
		if id == "listRelays" {
			want = "missingService"
		}
		if !strings.Contains(string(raw), want) {
			t.Fatal(string(raw))
		}
	}
	if len(found) != 2 {
		t.Fatal(found)
	}
}

func TestFacadeConcurrent(t *testing.T) {
	_, d, _ := setup(t)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := d.Invoke(context.Background(), apicore.Request{OperationID: "getTrack", RequestID: fmt.Sprintf("request-%d", i), Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: json.RawMessage(`{"path":{"id":"x"}}`)})
			if e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
}

func TestSettingsZeroPatch(t *testing.T) {
	_, d, p := setup(t)
	input := dto[apitypes.SettingsPatch]("SettingsPatch")
	input.ExpectedRevision = "1"
	raw, err := json.Marshal(apitypes.UpdateSettingsRequest{Body: input})
	if err != nil {
		t.Fatal(err)
	}
	r, e := invoke(d, "updateSettings", raw, registry.Bridge)
	if e != nil {
		t.Fatal(e)
	}
	received, err := json.Marshal(p.settingsInput)
	if err != nil {
		t.Fatal(err)
	}
	if string(received) != string(raw) {
		t.Fatal("settings patch changed at the facade boundary")
	}
	if r.Body.(apitypes.Settings).Revision != "2" {
		t.Fatal(r)
	}
}

func TestMissingPort(t *testing.T) {
	f := New(Deps{})
	d, err := apicore.NewDispatcher(apicore.Options{Capabilities: f, ValidateResponses: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.RegisterAll(d); err != nil {
		t.Fatal(err)
	}
	_, e := invoke(d, "getTrack", json.RawMessage(`{}`), registry.Bridge)
	if e == nil || e.Code != "capability_unavailable" || e.Details.(apitypes.CapabilityErrorDetails).Reason != "missingService" {
		t.Fatal(e)
	}
}

func ptrProjection(v string) *string { return &v }
