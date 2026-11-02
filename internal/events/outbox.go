package events

import (
	"context"
	"sort"
	"sync"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// AckStore durably records an applied/failed/superseded acknowledgement before
// it is removed from memory. Calls occur without broker or outbox locks;
// implementations must accept duplicate acknowledgements idempotently.
// The report handler validates the engine instance and outcome before calling Ack.
type AckStore interface {
	Ack(context.Context, apicore.Principal, apitypes.PlaybackDirective) error
}

// DirectiveOutbox never persists directives across a broker incarnation.
// IDs are globally unique; each entry retains its session, device and engine.
type DirectiveOutbox struct {
	mu      sync.Mutex
	entries map[string]Envelope
}

func newOutbox() *DirectiveOutbox { return &DirectiveOutbox{entries: map[string]Envelope{}} }
func (o *DirectiveOutbox) pending(session string) []Envelope {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := []Envelope{}
	for _, e := range o.entries {
		d, _ := e.Payload.AsPlaybackDirective()
		if session == "" || d.SessionId == session {
			out = append(out, copyEnvelope(e))
		}
	}
	sort.Slice(out, func(i, j int) bool { a, _ := decimal(out[i].Sequence); b, _ := decimal(out[j].Sequence); return a < b })
	return out
}

// PendingDirectives is an internal snapshot projection. The caller must expose
// directive bodies only to receiver.report on the matching device and engine.
func (o *DirectiveOutbox) PendingDirectives(session string) []apitypes.PlaybackDirective {
	out := []apitypes.PlaybackDirective{}
	for _, e := range o.pending(session) {
		d, _ := e.Payload.AsPlaybackDirective()
		out = append(out, d)
	}
	return out
}
func (b *Broker) PendingDirectives(session string) []apitypes.PlaybackDirective {
	return b.outbox.PendingDirectives(session)
}
func (b *Broker) Ack(ctx context.Context, p apicore.Principal, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.outbox.mu.Lock()
	e, ok := b.outbox.entries[id]
	b.outbox.mu.Unlock()
	if !ok {
		return apicore.NotFound()
	}
	d, _ := e.Payload.AsPlaybackDirective()
	if p.Kind != apicore.Local && (p.Kind != apicore.Device || !p.Scopes.Has("receiver.report") || p.DeviceID != d.TargetDeviceId) {
		return apicore.PermissionDenied()
	}
	if b.options.AckStore == nil {
		return apicore.DependencyUnavailable()
	}
	if err := b.options.AckStore.Ack(ctx, p, d); err != nil {
		return err
	}
	b.outbox.mu.Lock()
	delete(b.outbox.entries, id)
	b.outbox.mu.Unlock()
	return nil
}
