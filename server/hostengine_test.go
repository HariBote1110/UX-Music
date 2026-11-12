package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
)

type testHostPlayer struct {
	mu            sync.Mutex
	snapshot      audio.PlaybackSnapshot
	paths         []string
	gains         []float64
	seeks         []float64
	volumes       []float64
	volume        float64
	playVolumes   []float64
	normalisation float64
	finished      func()
	pauses        int
	resumes       int
	stops         int
}

func (p *testHostPlayer) Play(path string, gain float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paths = append(p.paths, path)
	p.gains = append(p.gains, gain)
	p.playVolumes = append(p.playVolumes, p.volume)
	p.snapshot = audio.PlaybackSnapshot{Playing: true, Duration: 180}
	return nil
}
func (p *testHostPlayer) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pauses++
	p.snapshot.Playing = false
	p.snapshot.Paused = true
	return nil
}
func (p *testHostPlayer) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resumes++
	p.snapshot.Playing = true
	p.snapshot.Paused = false
	return nil
}
func (p *testHostPlayer) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stops++
	p.snapshot.Playing = false
	p.snapshot.Paused = false
	return nil
}
func (p *testHostPlayer) Seek(v float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seeks = append(p.seeks, v)
	p.snapshot.Position = v
	return nil
}
func (p *testHostPlayer) SetVolume(v float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.volumes = append(p.volumes, v)
	p.volume = v
}
func (p *testHostPlayer) SetNormalisationGain(v float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.normalisation = v
}
func (p *testHostPlayer) SetOnFinished(f func()) { p.mu.Lock(); defer p.mu.Unlock(); p.finished = f }
func (p *testHostPlayer) Snapshot() audio.PlaybackSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshot
}
func (p *testHostPlayer) finish() {
	p.mu.Lock()
	p.snapshot.Position = p.snapshot.Duration
	p.snapshot.Playing = false
	f := p.finished
	p.mu.Unlock()
	if f != nil {
		f()
	}
}
func waitHost(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("host engine did not converge")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func playbackCall(t *testing.T, r *APIRuntime, op string, input any) any {
	t.Helper()
	return invokeRuntime(t, r, op, fmt.Sprintf("p2_%d", time.Now().UnixNano()), input).Body.(apicore.ResponseEnvelope).Result
}
func playbackSession(t *testing.T, r *APIRuntime, id string) api.PlaybackSession {
	t.Helper()
	return playbackCall(t, r, "getPlaybackSession", map[string]any{"path": map[string]string{"id": id}}).(api.PlaybackSession)
}
func seedHostTracks(t *testing.T, r *APIRuntime) []string {
	t.Helper()
	raw, err := os.ReadFile("../api/fixtures/track-extra.json")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{}
	changes := []repository.EntityChange{}
	for i, id := range []string{"a", "b", "c"} {
		var track api.Track
		if err = json.Unmarshal(raw, &track); err != nil {
			t.Fatal(err)
		}
		track.Id = id
		track.Statistics = api.TrackStatistics{PlayCount: "0"}
		path := filepath.Join(t.TempDir(), id+".flac")
		if err = os.WriteFile(path, []byte(fmt.Sprintf("local audio %d", i)), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		b, _ := json.Marshal(track)
		l, _ := json.Marshal(api.FileLocator{Path: path})
		changes = append(changes, repository.EntityChange{Collection: storage.Tracks, ID: id, Value: b}, repository.EntityChange{Collection: storage.FileLocators, ID: id, Value: l})
	}
	loudness, _ := json.Marshal(map[string]any{paths[0]: map[string]float64{"loudness": -20}})
	changes = append(changes, repository.EntityChange{Collection: storage.Legacy, ID: "loudness", Value: loudness})
	if _, err = r.repo.Commit(context.Background(), repository.CommitRequest{Entities: changes}); err != nil {
		t.Fatal(err)
	}
	return paths
}
func hostSession(t *testing.T, r *APIRuntime, target string) string {
	t.Helper()
	s := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": target, "policyOverrides": map[string]any{"expectedRevision": "0", "analysed": map[string]any{"kind": "set", "value": true}}}}).(api.PlaybackSession)
	if r.host != nil {
		waitHost(t, func() bool { s = playbackSession(t, r, s.SessionId); return s.EngineInstanceId != nil })
	}
	playbackCall(t, r, "replaceQueue", map[string]any{"path": map[string]string{"id": s.SessionId}, "body": map[string]any{"expectedRevision": s.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"a", "b", "c"}}}})
	return s.SessionId
}
func hostCommand(t *testing.T, r *APIRuntime, id, kind, key string, extra map[string]any) any {
	t.Helper()
	s := playbackSession(t, r, id)
	body := map[string]any{"kind": kind, "expectedRevision": s.Revision, "idempotencyKey": key}
	for k, v := range extra {
		body[k] = v
	}
	return playbackCall(t, r, "commandPlayback", map[string]any{"path": map[string]string{"id": id}, "body": body})
}
func TestHostEngineDirectives(t *testing.T) {
	baseline := runtime.NumGoroutine()
	p := &testHostPlayer{}
	ticks := make(chan time.Time, 1)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks})
	paths := seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	s := playbackSession(t, r, id)
	playbackCall(t, r, "setPlaybackProcessing", map[string]any{"path": map[string]string{"id": id}, "body": map[string]any{"expectedRevision": s.Revision, "processing": map[string]any{"equaliser": map[string]any{"enabled": false, "preampDb": 0, "bands": []any{}}, "normalisation": true, "liveCorrection": false, "targetLufs": -14}}})
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	hostCommand(t, r, id, "play", "play", nil)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) == 1 })
	p.mu.Lock()
	path, gain := p.paths[0], p.gains[0]
	p.mu.Unlock()
	if path != paths[0] || math.Abs(gain-math.Pow(10, 6.0/20)) > 1e-9 {
		t.Fatalf("play %s gain %v", path, gain)
	}
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	ticks <- time.Now()
	waitHost(t, func() bool {
		snap, _ := r.repo.Snapshot(context.Background())
		defer snap.Close()
		raw, _ := snap.Get(storage.PlaybackRuntime, id)
		var v api.PlaybackRuntimeRecord
		_ = json.Unmarshal(raw, &v)
		return v.PositionObservedAt != nil
	})
	p.finish()
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) == 2 && p.paths[1] == paths[1] })
	history := playbackCall(t, r, "listPlayHistory", map[string]any{}).(api.PlayHistoryPage)
	if len(history.Items) != 1 || history.Items[0].Observation.TrackId != "a" {
		t.Fatalf("history %+v", history)
	}
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	hostCommand(t, r, id, "pause", "pause", nil)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.pauses == 1 })
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	hostCommand(t, r, id, "seek", "seek", map[string]any{"positionSeconds": 12.0})
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.seeks) == 1 && p.seeks[0] == 12 })
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	hostCommand(t, r, id, "play", "resume", nil)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.resumes == 1 })
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	s = playbackSession(t, r, id)
	q := map[string]any{"path": map[string]string{"id": id}, "body": map[string]any{"kind": "next", "expectedRevision": s.Revision, "idempotencyKey": "next-once"}}
	playbackCall(t, r, "commandPlayback", q)
	playbackCall(t, r, "commandPlayback", q)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) == 3 && p.paths[2] == paths[2] })
	r.Close()
	waitHost(t, func() bool { return runtime.NumGoroutine() <= baseline+3 })
}
func TestRecoverOnBoot(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	seedHostTracks(t, r)
	identity := playbackCall(t, r, "getIdentity", struct{}{}).(api.Identity)
	id := hostSession(t, r, identity.DeviceId)
	playbackCall(t, r, "attachPlaybackEngine", map[string]any{"body": map[string]any{"targetDeviceId": identity.DeviceId, "engineInstanceId": "eng_recovery", "bootEpoch": "boot_receiver", "profile": map[string]any{"kind": "host", "acceptedProfiles": []string{"original"}, "supportedActions": []string{"prepare", "play", "stop"}}, "supportedActions": []string{"prepare", "play", "stop"}}})
	hostCommand(t, r, id, "play", "recover-play", nil)
	before := playbackSession(t, r, id)
	r.Close()
	r2 := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	after := playbackSession(t, r2, id)
	var a, b uint64
	fmt.Sscan(before.AuthorityEpoch, &a)
	fmt.Sscan(after.AuthorityEpoch, &b)
	if after.Phase != "interrupted" || b != a+1 || after.BootEpoch == before.BootEpoch || len(r2.Broker.PendingDirectives(id)) != 0 || (after.PendingDirectives != nil && len(*after.PendingDirectives) != 0) {
		t.Fatalf("recovery before=%+v after=%+v", before, after)
	}
	p := &testHostPlayer{}
	r2.Close()
	r3 := runtimeFor(t, APIRuntimeOptions{DataDir: dir, HostPlayer: p})
	r3.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.paths) != 0 {
		t.Fatal("recovery auto-played")
	}
}

func TestHostEngineDirectivesOrderAndFencing(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	actions := []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing"}
	attach := func(instance string) {
		playbackCall(t, r, "attachPlaybackEngine", api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: r.hostDeviceID, EngineInstanceId: instance, BootEpoch: r.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}})
	}
	attach("eng_order")
	hostCommand(t, r, id, "play", "order-play", nil)
	directives := r.Broker.PendingDirectives(id)
	if len(directives) < 3 {
		t.Fatal(directives)
	}
	p := &testHostPlayer{}
	h := &hostEngine{runtime: r, player: p, ctx: context.Background(), instance: "eng_order", clock: time.Now, finished: make(chan hostFinish, 4), prepared: map[string]hostPrepared{}, last: map[hostSequence]uint64{}}
	// The play directive follows its prepare and the session volume; send it first.
	h.directive(directives[2])
	p.mu.Lock()
	plays := len(p.paths)
	p.mu.Unlock()
	if plays != 0 {
		t.Fatal("out-of-order play executed")
	}
	for _, d := range directives {
		h.directive(d)
	}
	p.mu.Lock()
	plays = len(p.paths)
	p.mu.Unlock()
	if plays != 1 {
		t.Fatalf("deduplicated plays=%d", plays)
	}
	s := playbackSession(t, r, id)
	if s.AckedDirectiveWatermark != s.DirectiveWatermark || len(r.Broker.PendingDirectives(id)) != 0 {
		t.Fatalf("outbox not acknowledged %+v", s)
	}
	// A valid but unsupported action must produce a failed directive ack.
	var unsupported api.DirectiveAction
	_ = json.Unmarshal([]byte(`{"kind":"officialEmbed","videoId":"unsupported"}`), &unsupported)
	if err := h.execute(api.PlaybackDirective{Action: unsupported}); err == nil {
		t.Fatal("unsupported action accepted")
	}
	attach("eng_newer")
	// Send the old epoch as a real online report to exercise rejected receipts.
	if h.report(id, directives[0].AuthorityEpoch, api.EngineReport{Kind: "position"}) {
		t.Fatal("stale report accepted")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !h.fenced || p.stops == 0 {
		t.Fatal("stale executor did not stop")
	}
}

func TestHostEngineDirectivesAcrossInstances(t *testing.T) {
	dir := runtimeData(t)
	ticks := make(chan time.Time)
	first := &testHostPlayer{}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, HostPlayer: first, hostTicks: ticks})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", "first-instance", nil)
	waitHost(t, func() bool {
		s := playbackSession(t, r, id)
		return s.AckedDirectiveWatermark == s.DirectiveWatermark && first.Snapshot().Playing
	})
	first.finish()
	waitHost(t, func() bool { first.mu.Lock(); defer first.mu.Unlock(); return len(first.paths) == 2 })
	r.Close()
	second := &testHostPlayer{}
	r2 := runtimeFor(t, APIRuntimeOptions{DataDir: dir, HostPlayer: second, hostTicks: ticks})
	hostCommand(t, r2, id, "play", "second-instance", nil)
	waitHost(t, func() bool {
		s := playbackSession(t, r2, id)
		return s.AckedDirectiveWatermark == s.DirectiveWatermark && second.Snapshot().Playing
	})
	second.finish()
	waitHost(t, func() bool { second.mu.Lock(); defer second.mu.Unlock(); return len(second.paths) == 2 })
	history := playbackCall(t, r2, "listPlayHistory", map[string]any{}).(api.PlayHistoryPage)
	if len(history.Items) != 2 {
		t.Fatalf("cross-instance history %+v", history)
	}
}

func TestHostEngineDirectivesProcessingGainAuthority(t *testing.T) {
	p := &testHostPlayer{}
	h := &hostEngine{player: p, current: hostPrepared{entry: "entry", gain: 6}}
	for _, gain := range []*float64{hostGainPointer(-3), nil} {
		var action api.DirectiveAction
		_ = action.FromSetProcessingDirectiveAction(api.SetProcessingDirectiveAction{Kind: "setProcessing", GainDb: gain, Processing: api.PlaybackProcessing{Normalisation: true, TargetLufs: -14}})
		if err := h.execute(api.PlaybackDirective{Action: action}); err != nil {
			t.Fatal(err)
		}
		desired := 0.0
		if gain != nil {
			desired = *gain
		}
		if math.Abs(p.normalisation-math.Pow(10, (desired-6)/20)) > 1e-12 {
			t.Fatalf("gain=%v", p.normalisation)
		}
	}
}
func hostGainPointer(v float64) *float64 { return &v }

func TestHostEngineDirectivesHandoverKeepsAttachment(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	actions := []string{"prepare", "play", "stop"}
	attachment := playbackCall(t, r, "attachPlaybackEngine", api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: r.hostDeviceID, EngineInstanceId: "eng_handover", BootEpoch: r.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}}).(api.EngineAttachment)
	p := &testHostPlayer{}
	h := &hostEngine{runtime: r, player: p, ctx: context.Background(), instance: "eng_handover", attachment: attachment.AttachmentId}
	h.fence(id)
	if h.fenced {
		t.Fatal("live attachment permanently fenced")
	}
	playbackCall(t, r, "detachPlaybackEngine", api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: attachment.AttachmentId}, Body: api.EngineDetach{AttachmentId: attachment.AttachmentId, LastReportSequence: "0", Reason: "disconnected"}})
	h.fence(id)
	if !h.fenced {
		t.Fatal("detached attachment remained executable")
	}
}

// A new session starts at the persisted default volume, and the host player
// holds that volume before the first item plays, without any setVolume command.
func TestHostEngineAppliesPersistedVolumeBeforeFirstPlay(t *testing.T) {
	p := &testHostPlayer{}
	ticks := make(chan time.Time, 1)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks})
	paths := seedHostTracks(t, r)
	settings := runtimeDefaultSettings()
	settings.Revision = "1"
	settings.Playback.DefaultVolume = 0.4
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}}); err != nil {
		t.Fatal(err)
	}
	id := hostSession(t, r, r.hostDeviceID)
	if got := playbackSession(t, r, id).Volume; got != 0.4 {
		t.Fatalf("new session volume = %v, want persisted 0.4", got)
	}
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	hostCommand(t, r, id, "play", "first-play", nil)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) == 1 })
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paths[0] != paths[0] {
		t.Fatalf("played %s, want %s", p.paths[0], paths[0])
	}
	if p.playVolumes[0] != 0.4 {
		t.Fatalf("player volume at first play = %v, want persisted 0.4", p.playVolumes[0])
	}
}
