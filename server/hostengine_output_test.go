package server

import (
	"context"
	"errors"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
)

// namedOutputPlayer records the device selections the host output hooks request.
type namedOutputPlayer struct {
	HostPlayer
	selected []string
	followed []string
	pinned   bool
	err      error
}

func (p *namedOutputPlayer) SelectOutput(name string) error {
	p.selected = append(p.selected, name)
	return p.err
}

func (p *namedOutputPlayer) FollowPreferredOutput(name string) (bool, error) {
	p.followed = append(p.followed, name)
	return p.pinned, p.err
}

func outputIDPointer(id string) *api.OutputId {
	v := api.OutputId(id)
	return &v
}

func TestHostDevicePreferenceNameOnlyForHostDeviceOutputs(t *testing.T) {
	cases := []struct {
		name   string
		id     *api.OutputId
		want   string
		wantOK bool
	}{
		{"host device", outputIDPointer("hostDevice/USB DAC"), "USB DAC", true},
		{"host audio", outputIDPointer("hostAudio"), "", false},
		{"receiver", outputIDPointer("receiver/dev_1"), "", false},
		{"empty device name", outputIDPointer("hostDevice/"), "", false},
		{"unset", nil, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := hostDevicePreference(tc.id)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("hostDevicePreference = %q, %t; want %q, %t", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestSelectHostOutputRoutesDefaultAndNamedDevice(t *testing.T) {
	player := &namedOutputPlayer{}
	if err := selectHostOutput(player, ""); err != nil {
		t.Fatal(err)
	}
	if err := selectHostOutput(player, "USB"); err != nil {
		t.Fatal(err)
	}
	if len(player.selected) != 2 || player.selected[0] != "" || player.selected[1] != "USB" {
		t.Fatalf("selected = %q, want the default then USB", player.selected)
	}
	if err := selectHostOutput(struct{ HostPlayer }{}, "USB"); err == nil {
		t.Fatal("a player without output selection must refuse named devices")
	}
}

func TestPersistedPreferenceAppliesAtStartup(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	ctx := context.Background()

	// Nothing is stored yet: startup follows the default and selects nothing.
	player := &namedOutputPlayer{pinned: true}
	if err := applyPreferredHostOutput(ctx, repo, player); err != nil {
		t.Fatal(err)
	}
	if len(player.followed) != 0 {
		t.Fatalf("empty preference followed %v", player.followed)
	}

	if err := persistPreferredOutput(ctx, repo, "hostDevice/USB"); err != nil {
		t.Fatal(err)
	}
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := readRuntimeSettings(snap)
	_ = snap.Close()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Platform.PreferredOutputId == nil || string(*settings.Platform.PreferredOutputId) != "hostDevice/USB" {
		t.Fatalf("stored preference = %v, want hostDevice/USB", settings.Platform.PreferredOutputId)
	}

	if err := applyPreferredHostOutput(ctx, repo, player); err != nil {
		t.Fatal(err)
	}
	if len(player.followed) != 1 || player.followed[0] != "USB" {
		t.Fatalf("startup followed %v, want [USB]", player.followed)
	}

	if err := persistPreferredOutput(ctx, repo, "hostAudio"); err != nil {
		t.Fatal(err)
	}
	player.followed = nil
	if err := applyPreferredHostOutput(ctx, repo, player); err != nil {
		t.Fatal(err)
	}
	if len(player.followed) != 0 {
		t.Fatalf("hostAudio preference followed %v", player.followed)
	}
}

func TestStartupPreferenceFailureIsReturned(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	ctx := context.Background()
	if err := persistPreferredOutput(ctx, repo, "hostDevice/USB"); err != nil {
		t.Fatal(err)
	}
	want := errors.New("driver failed")
	if err := applyPreferredHostOutput(ctx, repo, &namedOutputPlayer{err: want}); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
