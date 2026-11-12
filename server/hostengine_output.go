package server

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

// hostDeviceOutputPrefix starts the outputId of a physical host output device.
const hostDeviceOutputPrefix = "hostDevice/"

// hostOutputSelector is implemented by host players that can move to a named
// output device. An empty name follows the system default.
type hostOutputSelector interface {
	SelectOutput(name string) error
}

// hostOutputFollower is implemented by host players that can remember a
// preferred device and pin to it when it is present.
type hostOutputFollower interface {
	FollowPreferredOutput(name string) (bool, error)
}

// hostDevicePreference returns the device name of a hostDevice/<name> preference.
// hostAudio, receiver outputs and an unset preference report false.
func hostDevicePreference(pref *api.OutputId) (string, bool) {
	if pref == nil {
		return "", false
	}
	name, ok := strings.CutPrefix(*pref, hostDeviceOutputPrefix)
	if !ok || name == "" {
		return "", false
	}
	return name, true
}

// selectHostOutput moves the host player to the named output, or to the system
// default for an empty name.
func selectHostOutput(player HostPlayer, name string) error {
	selector, ok := player.(hostOutputSelector)
	if !ok {
		return errors.New("host player cannot select an output")
	}
	return selector.SelectOutput(name)
}

// applyPreferredHostOutput applies the stored host output preference at startup.
// A stored device pins the player when it is present; otherwise the player follows
// the default and keeps the preference. hostAudio and an unset preference change nothing.
func applyPreferredHostOutput(ctx context.Context, repo repository.Repository, player HostPlayer) error {
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		return err
	}
	settings, err := readRuntimeSettings(snap)
	_ = snap.Close()
	if err != nil {
		return err
	}
	name, ok := hostDevicePreference(settings.Platform.PreferredOutputId)
	if !ok {
		return nil
	}
	follower, ok := player.(hostOutputFollower)
	if !ok {
		return errors.New("host player cannot follow a preferred output")
	}
	_, err = follower.FollowPreferredOutput(name)
	return err
}

// persistPreferredOutput stores the chosen host output through the same settings
// update path that clients use, so the change is revisioned and logged.
func persistPreferredOutput(ctx context.Context, repo repository.Repository, outputID string) error {
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		return err
	}
	current, err := readRuntimeSettings(snap)
	_ = snap.Close()
	if err != nil {
		return err
	}
	preferred := api.IdPatch{}
	if err := preferred.FromSetId(api.SetId{Kind: "set", Value: outputID}); err != nil {
		return err
	}
	patch := api.SettingsPatch{ExpectedRevision: current.Revision, Platform: &api.PlatformSettingsPatch{PreferredOutputId: &preferred}}
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "preferredOutput_" + uuid.NewString()}
	_, err = (&runtimeSettings{repo: repo}).UpdateSettings(ctx, caller, api.UpdateSettingsRequest{Body: patch})
	return err
}
