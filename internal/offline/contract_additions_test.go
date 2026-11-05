package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
)

func TestOfflineContractAdditions(t *testing.T) {
	f := setup(t, 3)
	p := must(f.plan("iPhone"))
	es := must(f.service.manifest(f.ctx, p.PlanId))
	ts := must(f.service.transitions(f.ctx, p.PlanId))
	for _, repeat := range []string{"off", "all", "one"} {
		got, effect, err := Step(p, es, ts, stateID(0, false, repeat), "previous", "")
		want := 0
		if repeat != "off" {
			want = len(es) - 1
		}
		if err != nil || got != stateID(want, false, repeat) || effect != "play" {
			t.Errorf("previous %s: %s %s %v", repeat, got, effect, err)
		}
	}
	for _, phase := range []api.OfflineStatePhase{"playing", "paused", "stopped", "ended", "failed"} {
		got := phaseFor(api.OfflineReconcileBatch{FinalState: &api.OfflineState{Phase: &phase}, Reports: []api.EngineReport{{Kind: "started", DeviceSequence: "1"}}})
		if string(got) != string(phase) {
			t.Errorf("phase=%s want=%s", got, phase)
		}
	}
}

func TestOfflineFinalPhaseAuthority(t *testing.T) {
	for _, phase := range []api.OfflineStatePhase{"playing", "paused", "stopped", "ended", "failed"} {
		t.Run(string(phase), func(t *testing.T) {
			f := setup(t, 5)
			p := must(f.plan("iPhone"))
			f.activate(p)
			b := f.batch(p, 1, 1, true)
			b.FinalState.Phase = &phase
			b.Reports = []api.EngineReport{{Kind: "started", DeviceSequence: "1", EngineInstanceId: "engine", AuthorityEpoch: p.AuthorityEpoch}}
			_, err := f.report(f.receiver("dev_phone"), b)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := must(f.core.OfflineSnapshot(f.ctx, "session"))
			want := string(phase)
			if want == "ended" || want == "failed" {
				want = "stopped"
			}
			if string(snapshot.Session.Phase) != want {
				t.Fatalf("phase=%s want=%s", snapshot.Session.Phase, want)
			}
		})
	}
}

type gainAssets struct{ gain float64 }

func (a gainAssets) ResolveAsset(ctx context.Context, c application.Caller, id api.TrackId, p api.EngineProfile) (api.OfflineManifestEntry, bool, error) {
	entry, available, err := (assets{}).ResolveAsset(ctx, c, id, p)
	entry.GainDb = &a.gain
	return entry, available, err
}
func TestOfflineManifestGainFixture(t *testing.T) {
	f := setup(t, 5)
	f.service.options.Assets = gainAssets{gain: 6}
	p := must(f.plan("iPhone"))
	entries := must(f.service.manifest(f.ctx, p.PlanId))
	h := sha256.New()
	for _, entry := range entries {
		if entry.GainDb == nil || *entry.GainDb != 6 {
			t.Fatal("gain lost")
		}
		h.Write(raw(entry))
		h.Write([]byte("\n"))
	}
	computed := hex.EncodeToString(h.Sum(nil))
	t.Logf("gain fixture hash=%s", computed)
	if computed != "76d3993bfa4fbb6efb0f84b51ac0bd42c19217cbb4a319de82323e2018c14ac5" {
		t.Fatal("gain fixture changed")
	}
	if p.ManifestHash != computed || computed == "334a06f7b018d8d7cd36f6ea055f89df14f6dfa481e01cde5aefb1d0996fa275" {
		t.Fatal("gain absent from manifest hash")
	}
}
