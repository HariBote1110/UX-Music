package server

import (
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/pkg/audio"
)

// The first listOutputs after the device watcher starts must already list the
// physical devices, without waiting for the device set or default to change.
func TestStartDeviceWatcherPublishesHostDevicesAtStartup(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	app := newOutputNamesApp()
	app.setHostOutputsObserver(r.observeHostOutputs)

	previousNames, previousDevices := systemOutputDeviceNames, audioListDevicesPlayer
	t.Cleanup(func() {
		systemOutputDeviceNames, audioListDevicesPlayer = previousNames, previousDevices
	})
	systemOutputDeviceNames = func() []string { return []string{"Alpha Out", "Beta Out"} }
	audioListDevicesPlayer = func(*audio.Player) ([]audio.Device, error) {
		return []audio.Device{{Name: "Alpha Out"}, {Name: "Beta Out"}}, nil
	}

	app.StartDeviceWatcher()
	t.Cleanup(app.StopDeviceWatcher)

	page := playbackCall(t, r, "listOutputs", api.ListOutputsRequest{}).(api.OutputPage)
	listed := map[string]bool{}
	for _, output := range page.Items {
		listed[string(output.OutputId)] = true
	}
	for _, want := range []string{"hostDevice/Alpha Out", "hostDevice/Beta Out"} {
		if !listed[want] {
			t.Errorf("listOutputs right after watcher start lacks %q; got %v", want, listed)
		}
	}
}
