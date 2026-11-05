package server

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/playback"
)

type sampledHostPlayer struct{ *testHostPlayer }

func (p sampledHostPlayer) Play(path string, gain float64) error {
	if err := p.testHostPlayer.Play(path, gain); err != nil {
		return err
	}
	p.mu.Lock()
	p.snapshot.Position = 26.75
	p.mu.Unlock()
	return nil
}

type hostStateSample struct {
	session, engine, epoch string
	anchor                 api.PlaybackPositionAnchor
	err                    error
}

type recordingHostObserver struct {
	playback.HostStateObserver
	mu      sync.Mutex
	samples []hostStateSample
	failure error
}

func (o *recordingHostObserver) ObserveHostState(ctx context.Context, session, engine, epoch string, anchor api.PlaybackPositionAnchor) error {
	err := o.failure
	if err == nil {
		err = o.HostStateObserver.ObserveHostState(ctx, session, engine, epoch, anchor)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.samples = append(o.samples, hostStateSample{session, engine, epoch, anchor, err})
	return err
}

func (o *recordingHostObserver) read() []hostStateSample {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]hostStateSample(nil), o.samples...)
}

func recordingHost(t *testing.T, failure error) (*APIRuntime, *testHostPlayer, *recordingHostObserver, chan time.Time) {
	t.Helper()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	p := &testHostPlayer{}
	o := &recordingHostObserver{HostStateObserver: r.Playback, failure: failure}
	ctx, cancel := context.WithCancel(r.ctx)
	h := &hostEngine{runtime: r, player: p, ctx: ctx, cancel: cancel, done: make(chan struct{}), instance: "eng_observer", clock: time.Now, finished: make(chan hostFinish, 16), prepared: map[string]hostPrepared{}, last: map[hostSequence]uint64{}, observer: o, nativeClock: &nativebridge.Clock{}}
	actions := []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing"}
	attachment := playbackCall(t, r, "attachPlaybackEngine", api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: r.hostDeviceID, EngineInstanceId: h.instance, BootEpoch: r.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}}).(api.EngineAttachment)
	h.attachment = attachment.AttachmentId
	sub, err := r.Broker.Subscribe(ctx, events.SubscribeRequest{Principal: apicore.LocalPrincipal(), Topics: []string{"engine", "playback"}, Lanes: []events.Lane{events.Directive, events.Invalidation}, EngineInstanceID: h.instance})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	h.sub = sub
	r.host = h
	ticks := make(chan time.Time)
	go h.run(ticks)
	return r, p, o, ticks
}

func TestHostEngineObserverWriterPath(t *testing.T) {
	r, p, observer, ticks := recordingHost(t, nil)
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", t.Name(), nil)
	waitHost(t, func() bool {
		s := playbackSession(t, r, id)
		samples := observer.read()
		return s.AckedDirectiveWatermark == s.DirectiveWatermark && len(samples) == int(hostNumber(s.DirectiveWatermark)) && len(samples) != 0 && samples[len(samples)-1].anchor.Playing
	})
	session := playbackSession(t, r, id)
	first := observer.read()
	if !reflect.DeepEqual(session.PositionAnchor, first[len(first)-1].anchor) {
		t.Errorf("acknowledgement replaced sample: anchor=%+v last=%+v", session.PositionAnchor, first[len(first)-1])
	}
	if first[0].session != id || first[0].engine != *session.EngineInstanceId || first[0].epoch != session.AuthorityEpoch || first[0].err != nil {
		t.Fatalf("sample=%+v session=%+v", first[0], session)
	}
	for range 3 {
		_ = playbackSession(t, r, id)
		clock, fft := r.NativePlaybackBuffers()
		_ = clock.Read()
		if fft != nil {
			_, _, _, _ = fft.Read(nil)
		}
		ticks <- time.Now()
	}
	if got := observer.read(); len(got) != len(first) {
		t.Fatalf("polling produced samples: before=%+v after=%+v", first, got)
	}
	// A finish sample must precede the next track's play sample.
	endedSnapshot := p.Snapshot()
	p.finish()
	waitHost(t, func() bool {
		s := playbackSession(t, r, id)
		samples := observer.read()
		return len(samples) == int(hostNumber(s.DirectiveWatermark))+1 && samples[len(samples)-1].anchor.Playing && s.AckedDirectiveWatermark == s.DirectiveWatermark
	})
	finished := observer.read()[len(first):]
	if finished[0].anchor.Playing || finished[0].anchor.PositionMs != endedSnapshot.Duration*1000 || !finished[len(finished)-1].anchor.Playing {
		t.Fatalf("finish and next-track samples=%+v snapshot=%+v", finished, endedSnapshot)
	}
	first = observer.read()
	// A delayed callback for a different entry must not publish a host sample.
	p.mu.Lock()
	finish := hostFinish{session: id, epoch: session.AuthorityEpoch, entry: hostPrepared{entry: "stale"}, snapshot: p.snapshot}
	p.mu.Unlock()
	r.host.finished <- finish
	ticks <- time.Now()
	if len(observer.read()) != len(first) {
		t.Fatal("stale finish produced a sample")
	}
	// Replacing the engine changes authority; the stopped sample is stale and
	// must remain visible to the test without affecting the executor lifecycle.
	actions := []string{"prepare", "play", "stop"}
	playbackCall(t, r, "attachPlaybackEngine", api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: r.hostDeviceID, EngineInstanceId: "eng_replacement", BootEpoch: r.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}})
	waitHost(t, func() bool { return len(observer.read()) > len(first) })
	samples := observer.read()
	last := samples[len(samples)-1]
	snapshot := p.Snapshot()
	if last.err == nil || last.anchor.Playing || last.anchor.PositionMs != snapshot.Position*1000 || last.engine != first[0].engine || last.epoch != first[0].epoch {
		t.Fatalf("fenced sample=%+v snapshot=%+v", last, snapshot)
	}
}

func TestHostEngineObserverErrorsAreIgnored(t *testing.T) {
	failure := errors.New("stale host sample")
	r, p, observer, _ := recordingHost(t, failure)
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	for _, kind := range []string{"play", "pause", "play", "seek", "stop"} {
		before := len(observer.read())
		extra := map[string]any{"positionSeconds": p.Snapshot().Duration / 2}
		if kind != "seek" {
			extra = nil
		}
		hostCommand(t, r, id, kind, kind+time.Now().String(), extra)
		waitHost(t, func() bool {
			s := playbackSession(t, r, id)
			return s.AckedDirectiveWatermark == s.DirectiveWatermark && len(observer.read()) == int(hostNumber(s.DirectiveWatermark)) && len(observer.read()) > before
		})
		for _, sample := range observer.read()[before:] {
			if !errors.Is(sample.err, failure) {
				t.Fatalf("observer error=%v want %v", sample.err, failure)
			}
		}
	}
}

func (p sampledHostPlayer) Seek(position float64) error {
	return p.testHostPlayer.Seek(position / 2)
}

func TestHostEngineObservesActualState(t *testing.T) {
	p := sampledHostPlayer{&testHostPlayer{}}
	now := time.Now().UTC()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: make(chan time.Time), Clock: func() time.Time { return now }})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	assertAnchor := func(t *testing.T) api.PlaybackSession {
		t.Helper()
		var session api.PlaybackSession
		waitHost(t, func() bool {
			session = playbackSession(t, r, id)
			return session.AckedDirectiveWatermark == session.DirectiveWatermark
		})
		snapshot := p.Snapshot()
		playing := snapshot.Playing && !snapshot.Paused
		rate := 0.0
		if playing {
			rate = 1
		}
		want := api.PlaybackPositionAnchor{PositionMs: snapshot.Position * 1000, AnchoredAt: now, Playing: playing, Rate: rate}
		if snapshot.Duration > 0 {
			ms := snapshot.Duration * 1000
			want.DurationMs = &ms
		}
		deadline := time.Now().Add(5 * time.Second)
		for !reflect.DeepEqual(session.PositionAnchor, want) {
			if time.Now().After(deadline) {
				t.Fatalf("anchor=%+v want snapshot anchor=%+v", session.PositionAnchor, want)
			}
			time.Sleep(5 * time.Millisecond)
			session = playbackSession(t, r, id)
		}
		return session
	}
	for _, kind := range []string{"play", "pause", "play", "seek", "next"} {
		t.Run(kind, func(t *testing.T) {
			var extra map[string]any
			if kind == "seek" {
				extra = map[string]any{"positionSeconds": p.Snapshot().Duration / 3}
			}
			hostCommand(t, r, id, kind, t.Name(), extra)
			assertAnchor(t)
		})
	}
	before := assertAnchor(t)
	p.finish()
	waitHost(t, func() bool {
		session := playbackSession(t, r, id)
		return session.CurrentEntryId != nil && before.CurrentEntryId != nil && *session.CurrentEntryId != *before.CurrentEntryId && p.Snapshot().Playing
	})
	assertAnchor(t)
	p.finish()
	waitHost(t, func() bool {
		session := playbackSession(t, r, id)
		return session.Phase == "stopped" && session.AckedDirectiveWatermark == session.DirectiveWatermark
	})
	assertAnchor(t)
}

func TestHostEngineObservesEngineSwapWithoutPlayback(t *testing.T) {
	dir := runtimeData(t)
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	first := sampledHostPlayer{&testHostPlayer{}}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, HostPlayer: first, hostTicks: make(chan time.Time), Clock: clock})
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", t.Name(), nil)
	waitHost(t, func() bool {
		s := playbackSession(t, r, id)
		return s.PositionAnchor.PositionMs == first.Snapshot().Position*1000 && s.AckedDirectiveWatermark == s.DirectiveWatermark
	})
	previous := playbackSession(t, r, id)
	r.Close()
	second := &testHostPlayer{}
	r2 := runtimeFor(t, APIRuntimeOptions{DataDir: dir, HostPlayer: second, hostTicks: make(chan time.Time), Clock: clock})
	snapshot := second.Snapshot()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := playbackSession(t, r2, id)
		if s.EngineInstanceId != nil && *s.EngineInstanceId != *previous.EngineInstanceId && s.AuthorityEpoch != previous.AuthorityEpoch && s.PositionAnchor.PositionMs == snapshot.Position*1000 && s.PositionAnchor.Playing == snapshot.Playing && s.PositionAnchor.Rate == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("swapped engine session=%+v snapshot=%+v", s, snapshot)
		}
		time.Sleep(5 * time.Millisecond)
	}
	second.mu.Lock()
	defer second.mu.Unlock()
	if len(second.paths) != 0 {
		t.Fatal("engine swap started playback")
	}
}
