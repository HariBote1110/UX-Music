package server

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
)

// HostPlayer is exclusively owned by the executor while it is attached.
// Product startup opts in with UXM_HOST_EXECUTOR=1 during Phase 4.
type HostPlayer interface {
	Play(string, float64) error
	Pause() error
	Resume() error
	Stop() error
	Seek(float64) error
	SetVolume(float64)
	SetNormalisationGain(float64)
	SetOnFinished(func())
	Snapshot() audio.PlaybackSnapshot
}

// AudioHostPlayer adapts an existing player without taking ownership of Close.
type AudioHostPlayer struct{ *audio.Player }

var _ HostPlayer = AudioHostPlayer{}

var audioHostPlayerForApp = func(player *audio.Player) HostPlayer { return AudioHostPlayer{player} }

// SelectOutput pins the player to the named output device, or follows the
// system default for an empty name.
func (p AudioHostPlayer) SelectOutput(name string) error {
	if name == "" {
		return p.SetDevice("default")
	}
	return p.SetDeviceByName(name)
}

// FollowPreferredOutput remembers the preferred device and pins to it when present.
func (p AudioHostPlayer) FollowPreferredOutput(name string) (bool, error) {
	return p.FollowPreferredDevice(name)
}

// appHostPlayer releases ownership only after the executor has stopped and
// detached. Close of the audio device remains the App's responsibility.
type appHostPlayer struct {
	HostPlayer
	app  *App
	once sync.Once
}

func (a *App) acquireHostPlayback() (*appHostPlayer, error) {
	p := &appHostPlayer{HostPlayer: audioHostPlayerForApp(a.audioPlayer), app: a}
	appPlaybackOwnership.Lock()
	if appPlaybackOwnership.owners[a] {
		// A second wrapper would fight the first over the player's
		// callbacks, and releasing either would delete the ownership
		// record while the other is still active.
		appPlaybackOwnership.Unlock()
		return nil, fmt.Errorf("host playback already acquired")
	}
	appPlaybackOwnership.owners[a] = true
	appPlaybackOwnership.Unlock()
	p.SetOnFinished(nil)
	if err := p.Stop(); err != nil {
		p.releasePlayback()
		return nil, err
	}
	a.audioPlayer.SetLocalMuted(false)
	return p, nil
}

func (p *appHostPlayer) releasePlayback() {
	p.once.Do(func() {
		appPlaybackOwnership.Lock()
		defer appPlaybackOwnership.Unlock()
		p.SetOnFinished(p.app.handlePlaybackFinished)
		delete(appPlaybackOwnership.owners, p.app)
	})
}

type hostPrepared struct {
	entry, track, path string
	gain               float64
	occurrence         int
}

func hostPrepareKey(session, epoch, sequence string) string {
	return session + "/" + epoch + "/" + sequence
}
func (h *hostEngine) execute(d api.PlaybackDirective) error {
	kind, err := d.Action.Discriminator()
	if err != nil {
		return apicore.CapabilityUnavailable()
	}
	switch kind {
	case "prepare":
		a, err := d.Action.AsPrepareDirectiveAction()
		if err != nil {
			return err
		}
		snap, err := h.runtime.repo.Snapshot(h.ctx)
		if err != nil {
			return err
		}
		defer snap.Close()
		queue, err := runtimeRead[api.PlaybackQueueRecord](snap, storage.PlaybackQueues, d.SessionId)
		if err != nil {
			return err
		}
		for _, entry := range queue.Entries {
			if entry.EntryId == a.EntryId {
				locator, err := runtimeRead[api.FileLocator](snap, storage.FileLocators, entry.TrackId)
				if err != nil {
					return err
				}
				p := hostPrepared{entry: a.EntryId, track: entry.TrackId, path: locator.Path}
				if a.GainDb != nil {
					p.gain = *a.GainDb
				}
				if a.EntryOccurrence != nil {
					p.occurrence = *a.EntryOccurrence
				}
				h.prepared[hostPrepareKey(d.SessionId, d.AuthorityEpoch, d.DirectiveSequence)] = p
				return nil
			}
		}
		return apicore.NotFound()
	case "play":
		if d.DependsOnSequence == nil {
			return apicore.CapabilityUnavailable()
		}
		key := hostPrepareKey(d.SessionId, d.AuthorityEpoch, *d.DependsOnSequence)
		prepared, ok := h.prepared[key]
		if !ok {
			return apicore.NotFound()
		}
		// Prefetch prepares never change the active entry. The play directive
		// identifies its prepare even if a later command has changed the queue.
		for preparedKey := range h.prepared {
			prefix := hostPrepareKey(d.SessionId, d.AuthorityEpoch, "")
			if strings.HasPrefix(preparedKey, prefix) && hostNumber(strings.TrimPrefix(preparedKey, prefix)) <= hostNumber(d.DirectiveSequence) {
				delete(h.prepared, preparedKey)
			}
		}
		previous := h.current
		h.current = prepared
		finish := hostFinish{session: d.SessionId, epoch: d.AuthorityEpoch, entry: prepared}
		h.player.SetOnFinished(func() {
			event := finish
			event.snapshot = h.player.Snapshot()
			select {
			case h.finished <- event:
			case <-h.ctx.Done():
			default:
			}
		})
		if previous.entry == prepared.entry && h.player.Snapshot().Paused {
			h.current.gain = previous.gain
			h.player.SetNormalisationGain(math.Pow(10, (prepared.gain-previous.gain)/20))
			if err := h.player.Resume(); err != nil {
				h.current = hostPrepared{}
				return err
			}
			return nil
		}
		h.player.SetNormalisationGain(1)
		if err := h.playWithOutputRecovery(prepared); err != nil {
			// Nothing is playing this entry after a failed start.
			h.current = hostPrepared{}
			return err
		}
		return nil
	case "pause":
		return h.player.Pause()
	case "stop":
		h.current = hostPrepared{}
		return h.player.Stop()
	case "seek":
		a, err := d.Action.AsSeekDirectiveAction()
		if err != nil {
			return err
		}
		return h.player.Seek(a.PositionSeconds)
	case "setVolume":
		a, err := d.Action.AsSetVolumeDirectiveAction()
		if err != nil {
			return err
		}
		h.player.SetVolume(math.Max(0, math.Min(1, a.Volume)))
		return nil
	case "setProcessing":
		a, err := d.Action.AsSetProcessingDirectiveAction()
		if err != nil {
			return err
		}
		if player, ok := h.player.(hostEqualiserPlayer); ok {
			bands := make([]float64, len(a.Processing.Equaliser.Bands))
			for i, band := range a.Processing.Equaliser.Bands {
				bands[i] = band.GainDb
			}
			player.SetEqualizer(a.Processing.Equaliser.Enabled, a.Processing.Equaliser.PreampDb, bands)
		} else if a.Processing.Equaliser.Enabled {
			return apicore.CapabilityUnavailable()
		}
		desiredDb := 0.0
		if a.GainDb != nil {
			desiredDb = *a.GainDb
		}
		gain := math.Pow(10, (desiredDb-h.current.gain)/20)
		h.player.SetNormalisationGain(gain)
		return nil
	default:
		return apicore.CapabilityUnavailable()
	}
}

// hostOutputRecoverer re-resolves the output device after a failed stream open.
type hostOutputRecoverer interface {
	RecoverOutput() error
}

// playWithOutputRecovery starts prepared audio. If the start fails, it recovers
// the output device once and tries again. A failed recovery returns the original error.
func (h *hostEngine) playWithOutputRecovery(prepared hostPrepared) error {
	gain := math.Pow(10, prepared.gain/20)
	err := h.player.Play(prepared.path, gain)
	if err == nil {
		return nil
	}
	recoverer, ok := h.player.(hostOutputRecoverer)
	if !ok {
		return err
	}
	if recoverErr := recoverer.RecoverOutput(); recoverErr != nil {
		fmt.Printf("[Audio] Output recovery failed: %v\n", recoverErr)
		return err
	}
	return h.player.Play(prepared.path, gain)
}

// hostEqualiserPlayer applies the audio engine's existing equaliser controls.
type hostEqualiserPlayer interface {
	SetEqualizer(bool, float64, []float64)
}

func (p *appHostPlayer) RecoverOutput() error {
	recoverer, ok := p.HostPlayer.(hostOutputRecoverer)
	if !ok {
		return errors.New("host player cannot recover its output")
	}
	return recoverer.RecoverOutput()
}

func (p *appHostPlayer) SelectOutput(name string) error {
	selector, ok := p.HostPlayer.(hostOutputSelector)
	if !ok {
		return errors.New("host player cannot select an output")
	}
	return selector.SelectOutput(name)
}

func (p *appHostPlayer) FollowPreferredOutput(name string) (bool, error) {
	follower, ok := p.HostPlayer.(hostOutputFollower)
	if !ok {
		return false, errors.New("host player cannot follow a preferred output")
	}
	return follower.FollowPreferredOutput(name)
}

func (p *appHostPlayer) SetEqualizer(enabled bool, preamp float64, bands []float64) {
	if player, ok := p.HostPlayer.(hostEqualiserPlayer); ok {
		player.SetEqualizer(enabled, preamp, bands)
	}
}
