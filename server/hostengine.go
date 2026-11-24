package server

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
)

type hostFinish struct {
	session, epoch string
	entry          hostPrepared
	snapshot       audio.PlaybackSnapshot
}
type hostSequence struct{ session, epoch string }
type hostEngine struct {
	runtime        *APIRuntime
	player         HostPlayer
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	sub            *events.Subscription
	instance       string
	attachment     string
	sequence       uint64
	clock          func() time.Time
	finished       chan hostFinish
	prepared       map[string]hostPrepared
	current        hostPrepared
	session, epoch string
	last           map[hostSequence]uint64
	pending        map[hostSequence]map[uint64]api.PlaybackDirective
	fenced         bool
	nativeClock    *nativebridge.Clock
	nativeFFT      *nativebridge.FFT
	spectrum       []float32
	observer       playback.HostStateObserver
	// Waveform levels replace the legacy bins in nativeFFT when waveSource is set.
	// waveMu guards waveLevels; the timer goroutine and the executor both write them.
	waveMu         sync.Mutex
	waveLevels     [audio.WaveformBandCount]float32
	waveSource     bool
	waveGeneration atomic.Uint64 // last snapshot generation published by the executor
}

func (h *hostEngine) invoke(ctx context.Context, op string, input any) (any, *apicore.APIError) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, apicore.InvalidRequest()
	}
	p := apicore.LocalPrincipal()
	p.DeviceID = h.runtime.hostDeviceID
	result, failure := h.runtime.Dispatcher.Invoke(ctx, apicore.Request{OperationID: op, RequestID: "host_" + uuid.NewString(), Transport: registry.Bridge, Principal: p, Input: raw})
	if failure != nil {
		return nil, failure
	}
	if envelope, ok := result.Body.(apicore.ResponseEnvelope); ok {
		return envelope.Result, nil
	}
	return result.Body, nil
}
func newHostEngine(r *APIRuntime, p HostPlayer, ticks <-chan time.Time, clock func() time.Time) (*hostEngine, error) {
	ctx, cancel := context.WithCancel(r.ctx)
	h := &hostEngine{runtime: r, player: p, ctx: ctx, cancel: cancel, done: make(chan struct{}), instance: "eng_" + uuid.NewString(), clock: clock, finished: make(chan hostFinish, 16), prepared: map[string]hostPrepared{}, last: map[hostSequence]uint64{}}
	h.nativeClock, h.nativeFFT = &nativebridge.Clock{}, &nativebridge.FFT{}
	h.observer = r.Playback
	actions := []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing"}
	// The schema names the hostAudio output's engine profile "host".
	result, err := h.invoke(ctx, "attachPlaybackEngine", api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: r.hostDeviceID, EngineInstanceId: h.instance, BootEpoch: r.bootEpoch, Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: actions}, SupportedActions: actions}})
	if err != nil {
		cancel()
		return nil, err
	}
	h.attachment = result.(api.EngineAttachment).AttachmentId
	sub, e := r.Broker.Subscribe(ctx, events.SubscribeRequest{Principal: apicore.LocalPrincipal(), Topics: []string{"engine", "playback"}, Lanes: []events.Lane{events.Directive, events.Invalidation}, EngineInstanceID: h.instance})
	if e != nil {
		cancel()
		h.detach()
		return nil, e
	}
	h.sub = sub
	h.attachWaveform()
	h.publishNative()
	go h.run(ticks)
	return h, nil
}
func (h *hostEngine) detach() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = h.invoke(ctx, "detachPlaybackEngine", api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: h.attachment}, Body: api.EngineDetach{AttachmentId: h.attachment, LastReportSequence: strconv.FormatUint(h.sequence, 10), Reason: "shutdown"}})
}
func (h *hostEngine) close() {
	h.cancel()
	<-h.done
	h.detach()
	if player, ok := h.player.(*appHostPlayer); ok {
		player.releasePlayback()
	}
}
func (h *hostEngine) run(ticks <-chan time.Time) {
	defer close(h.done)
	defer h.releaseWaveform()
	defer func() { _ = h.player.Stop(); h.publishNative(); _ = h.observeHostState() }()
	defer h.player.SetOnFinished(nil)
	defer h.sub.Close()
	var ticker *time.Ticker
	if ticks == nil {
		ticker = time.NewTicker(time.Second)
		defer ticker.Stop()
		ticks = ticker.C
	}
	frames := make(chan events.Frame)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for {
			frame, err := h.sub.Next(h.ctx)
			if err != nil {
				return
			}
			select {
			case frames <- frame:
			case <-h.ctx.Done():
				return
			}
			if frame.Error != nil {
				return
			}
		}
	}()
	defer func() { h.cancel(); <-pumpDone }()
	h.discover()
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-h.sub.Done():
			return
		case frame := <-frames:
			if frame.Error != nil {
				return
			}
			if frame.Envelope == nil {
				continue
			}
			if frame.Envelope.Kind == "engine.directive" {
				d, err := frame.Envelope.Payload.AsPlaybackDirective()
				if err == nil {
					h.directive(d)
				}
			} else {
				h.discover()
			}
		case finish := <-h.finished:
			h.publishNative()
			if h.fenced || finish.session != h.session || finish.epoch != h.epoch || finish.entry.entry != h.current.entry || finish.entry.occurrence != h.current.occurrence {
				continue
			}
			_ = h.observeHostState()
			h.current = hostPrepared{}
			elapsed := math.Max(finish.snapshot.Position, finish.snapshot.Duration)
			observation := api.PlayObservation{ObservationId: "obs_" + uuid.NewString(), OriginDeviceId: h.runtime.hostDeviceID, TrackId: finish.entry.track, OccurredAt: h.clock(), ElapsedMilliseconds: int(elapsed * 1000), FinishReason: "ended", PlaybackSessionId: &finish.session, ExecutionEpoch: &finish.epoch, EntryId: &finish.entry.entry, EntryOccurrence: &finish.entry.occurrence}
			h.report(finish.session, finish.epoch, api.EngineReport{Kind: "ended", Observation: &observation, PositionSeconds: &elapsed})
		case <-ticks:
			h.publishNative()
			if !h.fenced && h.current.entry != "" {
				snapshot := h.player.Snapshot()
				if snapshot.Playing {
					h.report(h.session, h.epoch, api.EngineReport{Kind: "position", PositionSeconds: &snapshot.Position})
				}
			}
		}
	}
}

// Discover claims newly created sessions through the public API. An idle engine
// can attach before a session exists; it must never reclaim a newer attachment.
func (h *hostEngine) discover() {
	if h.fenced {
		return
	}
	snap, err := h.runtime.repo.Snapshot(h.ctx)
	if err != nil {
		return
	}
	var sessions []api.PlaybackSession
	after := ""
	for {
		entries, next := snap.List(storage.PlaybackSessions, repository.ListOptions{After: after, Limit: 1000})
		for _, e := range entries {
			var s api.PlaybackSession
			if json.Unmarshal(e.Value, &s) == nil {
				sessions = append(sessions, s)
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	err = snap.Err()
	_ = snap.Close()
	if err != nil {
		return
	}
	for _, session := range sessions {
		if session.TargetDeviceId != h.runtime.hostDeviceID || session.State == "closed" {
			continue
		}
		if session.EngineInstanceId != nil {
			if *session.EngineInstanceId != h.instance {
				h.fence(session.SessionId)
			} else if h.session != session.SessionId || h.epoch != session.AuthorityEpoch {
				h.session, h.epoch = session.SessionId, session.AuthorityEpoch
				h.publishNative()
				_ = h.observeHostState()
			}
			continue
		}
		result, failure := h.invoke(h.ctx, "claimPlaybackTarget", api.ClaimPlaybackTargetRequest{Path: api.ClaimPlaybackTargetPath{Id: session.SessionId}, Body: api.TargetClaim{ExpectedRevision: session.Revision, ExpectedAuthorityEpoch: session.AuthorityEpoch, TargetDeviceId: h.runtime.hostDeviceID, EngineInstanceId: h.instance, ReleasePrevious: false}})
		if failure == nil {
			claimed := result.(api.PlaybackSession)
			if claimed.EngineInstanceId != nil && *claimed.EngineInstanceId == h.instance {
				// Claiming an idle session does not change the player's state.
				h.session, h.epoch = claimed.SessionId, claimed.AuthorityEpoch
			}
		}
	}
}
func (h *hostEngine) fence(session string) {
	// A target handover leaves a live attachment idle. Only replacement or
	// detachment fences the instance permanently; it may be claimed again.
	h.fenced = true
	if snap, err := h.runtime.repo.Snapshot(h.ctx); err == nil {
		attachment, readErr := runtimeRead[api.EngineAttachmentRecord](snap, storage.EngineAttachments, h.attachment)
		if readErr == nil && attachment.EngineInstanceId == h.instance && attachment.State != "detached" {
			h.fenced = false
		}
		_ = snap.Close()
	}
	// Stop the player only when this fence actually retires the engine or
	// the fenced session is the one playing: fence is also invoked for
	// foreign sessions during discovery, and a still-valid engine must
	// not lose its own live playback to another session's takeover.
	if h.fenced || h.session == session {
		h.current = hostPrepared{}
		_ = h.player.Stop()
		h.publishNative()
		_ = h.observeHostState()
	}
	_, _ = h.invoke(h.ctx, "getPlaybackSession", api.GetPlaybackSessionRequest{Path: api.GetPlaybackSessionPath{Id: session}})
}
func hostNumber(v string) uint64 { n, _ := strconv.ParseUint(v, 10, 64); return n }
func (h *hostEngine) directive(d api.PlaybackDirective) {
	if h.fenced || d.EngineInstanceId != h.instance || d.TargetDeviceId != h.runtime.hostDeviceID {
		return
	}
	value, failure := h.invoke(h.ctx, "getPlaybackSession", api.GetPlaybackSessionRequest{Path: api.GetPlaybackSessionPath{Id: d.SessionId}})
	if failure != nil {
		return
	}
	session := value.(api.PlaybackSession)
	if session.EngineInstanceId == nil || *session.EngineInstanceId != h.instance || session.AuthorityEpoch != d.AuthorityEpoch {
		if session.EngineInstanceId != nil && *session.EngineInstanceId == h.instance && session.AuthorityEpoch == h.epoch {
			return
		}
		h.fence(d.SessionId)
		return
	}
	key := hostSequence{d.SessionId, d.AuthorityEpoch}
	last, seen := h.last[key]
	if !seen {
		last = hostNumber(session.AckedDirectiveWatermark)
	}
	sequence := hostNumber(d.DirectiveSequence)
	if sequence <= last {
		return
	}
	if d.SupersedesThrough != nil && hostNumber(*d.SupersedesThrough) > last {
		last = hostNumber(*d.SupersedesThrough)
	}
	if h.pending == nil {
		h.pending = map[hostSequence]map[uint64]api.PlaybackDirective{}
	}
	if h.pending[key] == nil {
		h.pending[key] = map[uint64]api.PlaybackDirective{}
	}
	if _, exists := h.pending[key][sequence]; !exists {
		h.pending[key][sequence] = d
	}
	for !h.fenced {
		next, ok := h.pending[key][last+1]
		if !ok {
			break
		}
		h.session, h.epoch = next.SessionId, next.AuthorityEpoch
		err := h.execute(next)
		h.publishNative()
		ack := api.DirectiveAck{DirectiveId: next.DirectiveId, DirectiveSequence: next.DirectiveSequence, Outcome: "applied"}
		if err != nil {
			ack.Outcome = "failed"
			e := apicore.CapabilityUnavailable().ErrorDTO()
			if apiError, ok := err.(*apicore.APIError); ok {
				e = apiError.ErrorDTO()
			}
			ack.Error = &e
		}
		if !h.report(next.SessionId, next.AuthorityEpoch, api.EngineReport{Kind: "directiveAck", DirectiveAck: &ack}) {
			return
		}
		// Even a prefetch acknowledgement can project the controller anchor.
		// Publish the real sample after the acknowledgement has committed.
		_ = h.observeHostState()
		last++
		h.last[key] = last
		delete(h.pending[key], last)
	}
}
