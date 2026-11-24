package events

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"math"
	"strconv"
	"sync"
	"time"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
)

type Options struct {
	// ChangeLogWatermark uses the attached repository sequence for public watermarks.
	ChangeLogWatermark   bool
	InvalidationCapacity int
	ProgressCapacity     int
	DirectiveCapacity    int
	ReplayCapacity       int
	ReplayLifetime       time.Duration
	PendingCapacity      int
	AckStore             AckStore
}
type SubscribeRequest struct {
	Principal        apicore.Principal
	Topics           []string
	Lanes            []Lane
	After            string
	EngineInstanceID string
}
type queued struct {
	revision uint64
	envelope Envelope
}
type Broker struct {
	mu            sync.Mutex
	options       Options
	epoch         string
	key           []byte
	sequence      uint64
	watermark     uint64
	replayFloor   uint64
	history       []Envelope
	subscriptions map[*Subscription]struct{}
	outbox        *DirectiveOutbox
	durable       uint64
	attached      bool
	detach        func()
	pending       []queued
	closed        bool
	deliveryErr   error
}

func format(n uint64) string { return strconv.FormatUint(n, 10) }
func NewBroker(o Options) (*Broker, error) {
	if o.InvalidationCapacity <= 0 {
		o.InvalidationCapacity = 256
	}
	if o.ProgressCapacity <= 0 {
		o.ProgressCapacity = 256
	}
	if o.DirectiveCapacity <= 0 {
		o.DirectiveCapacity = 256
	}
	if o.ReplayCapacity <= 0 {
		o.ReplayCapacity = 4096
	}
	if o.ReplayLifetime <= 0 {
		o.ReplayLifetime = 24 * time.Hour
	}
	if o.PendingCapacity <= 0 {
		o.PendingCapacity = 4096
	}
	if err := loadSchema(); err != nil {
		return nil, err
	}
	key, err := cursorKey()
	if err != nil {
		return nil, err
	}
	epoch := make([]byte, 16)
	if _, err := rand.Read(epoch); err != nil {
		return nil, err
	}
	return &Broker{options: o, key: key, epoch: base64.RawURLEncoding.EncodeToString(epoch), subscriptions: map[*Subscription]struct{}{}, outbox: newOutbox()}, nil
}
func (b *Broker) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	detach := b.detach
	for s := range b.subscriptions {
		s.finishLocked(nil)
	}
	b.pending = nil
	b.history = nil
	b.mu.Unlock()
	if detach != nil {
		detach()
	}
}

// Watermark returns the last assigned sequence, including events pruned from replay.
func (b *Broker) Watermark() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.options.ChangeLogWatermark {
		return format(b.watermark)
	}
	return format(b.sequence)
}
func (b *Broker) Publish(ctx context.Context, e Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.publishLocked(e)
}
func (b *Broker) prepare(e Envelope) (Envelope, error) {
	if b.sequence == math.MaxUint64 {
		return e, apicore.ResyncRequired()
	}
	e = copyEnvelope(e)
	if e.ResourceID != "" {
		e.ResourceId = e.ResourceID
	}
	e.EventId = b.epoch + "_" + format(b.sequence+1)
	e.position = b.sequence + 1
	e.Sequence = format(e.position)
	if b.options.ChangeLogWatermark {
		e.Sequence = format(b.watermark)
	}
	e.Cursor = nil
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	return e, validateEnvelope(e)
}
func (b *Broker) publishLocked(e Envelope) error {
	if b.closed {
		return errors.New("broker closed")
	}
	e, err := b.prepare(e)
	if err != nil {
		return err
	}
	if e.Lane == Directive {
		d, _ := e.Payload.AsPlaybackDirective()
		b.outbox.mu.Lock()
		if _, exists := b.outbox.entries[d.DirectiveId]; exists {
			b.outbox.mu.Unlock()
			return apicore.PreconditionFailed()
		}
		b.outbox.entries[d.DirectiveId] = e
		b.outbox.mu.Unlock()
	}
	b.sequence++
	e.publishedAt = time.Now()
	b.history = append(b.history, e)
	b.pruneHistoryLocked()
	for s := range b.subscriptions {
		if s.accepts(e) {
			s.enqueueLocked(e)
		}
	}
	return nil
}
func (b *Broker) pruneHistoryLocked() {
	now := time.Now()
	for len(b.history) > 0 && (len(b.history) > b.options.ReplayCapacity || now.Sub(b.history[0].publishedAt) > b.options.ReplayLifetime) {
		b.replayFloor, _ = envelopePosition(b.history[0]), error(nil)
		b.history[0] = Envelope{}
		b.history = b.history[1:]
	}
}

// Err reports a deferred delivery failure. Such a failure retains the queued
// event and closes subscriptions for snapshot recovery rather than losing it.
func (b *Broker) Err() error { b.mu.Lock(); defer b.mu.Unlock(); return b.deliveryErr }
func normalise(r SubscribeRequest) (SubscribeRequest, error) {
	if r.Principal.Kind != apicore.Local && r.Principal.Kind != apicore.Device {
		return r, apicore.Unauthenticated()
	}
	r.Topics = sortedSet(r.Topics)
	if len(r.Topics) == 0 {
		return r, apicore.InvalidRequest()
	}
	scopes := apicore.ScopeSet{}
	for k := range r.Principal.Scopes {
		scopes[k] = struct{}{}
	}
	r.Principal.Scopes = scopes
	if len(r.Lanes) == 0 {
		r.Lanes = []Lane{Invalidation, Progress, Directive}
	} else {
		m := map[Lane]bool{}
		out := []Lane{}
		for _, l := range r.Lanes {
			if l != Invalidation && l != Progress && l != Directive {
				return r, apicore.InvalidRequest()
			}
			if !m[l] {
				out = append(out, l)
				m[l] = true
			}
		}
		r.Lanes = out
	}
	for _, topic := range r.Topics {
		scope, ok := topicScopes[topic]
		if !ok && topic != "jobs" {
			return r, apicore.InvalidRequest()
		}
		if r.Principal.Kind != apicore.Local {
			if topic == "jobs" {
				has := false
				for s := range scopes {
					has = has || featureScopes[s] && s != "local"
				}
				if !has {
					return r, apicore.PermissionDenied()
				}
			} else if scope == "local" || !scopes.Has(scope) {
				return r, apicore.PermissionDenied()
			}
		}
		if topic == "engine" && r.EngineInstanceID == "" {
			return r, apicore.InvalidRequest()
		}
	}
	return r, nil
}
func (b *Broker) Subscribe(ctx context.Context, r SubscribeRequest) (*Subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, err := normalise(r)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("broker closed")
	}
	b.pruneHistoryLocked()
	key := binding(r)
	after := b.sequence
	changeSequence := b.watermark
	if r.After != "" {
		after, err = b.parseCursor(r.After, key)
		if err == nil {
			changeSequence = cursorChangeSequence(r.After)
		}
		if err != nil {
			return nil, err
		}
	}
	s := &Subscription{broker: b, request: r, binding: key, notify: make(chan struct{}, 1), done: make(chan struct{}), progress: map[string]Envelope{}, cursor: b.cursor(after, key), watermark: after, changeSequence: changeSequence}
	b.subscriptions[s] = struct{}{}
	if r.After != "" {
		for _, e := range b.history {
			n := envelopePosition(e)
			if n > after && e.Lane != Directive && s.accepts(e) {
				s.enqueueLocked(e)
			}
		}
	}
	// The outbox is the sole replay source for directives: it excludes acked
	// entries and preserves order when pending entries precede the cursor.
	for _, e := range b.outbox.pending("") {
		if s.accepts(e) {
			s.enqueueLocked(e)
		}
	}
	s.stop = context.AfterFunc(ctx, s.Close)
	if s.closed {
		s.stop()
	}
	return s, nil
}

// Revoke closes all subscriptions for a device after a scope or credential change.
func (b *Broker) Revoke(deviceID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subscriptions {
		if s.request.Principal.DeviceID == deviceID {
			s.finishLocked(apicore.ResyncRequired())
		}
	}
}

// AttachRepository installs the callback before reading the initial snapshot,
// avoiding a lost commit between the snapshot and registration. Call once.
func (b *Broker) AttachRepository(repo repository.Repository) error {
	b.mu.Lock()
	if b.closed || b.attached {
		b.mu.Unlock()
		return apicore.PreconditionFailed()
	}
	b.attached = true
	b.mu.Unlock()
	detach := repo.Subscribe(func(c repository.CommitResult) {
		n, err := decimal(c.Revision)
		if err == nil {
			b.observeRepository(repo, n)
		}
	})
	snapshot, err := repo.Snapshot(context.Background())
	if err != nil {
		detach()
		b.mu.Lock()
		b.attached = false
		b.mu.Unlock()
		return err
	}
	revision, parseErr := decimal(snapshot.Revision())
	readErr := snapshot.Err()
	closeErr := snapshot.Close()
	if err = errors.Join(parseErr, readErr, closeErr); err != nil {
		detach()
		b.mu.Lock()
		b.attached = false
		b.mu.Unlock()
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		detach()
		return errors.New("broker closed")
	}
	b.detach = detach
	b.mu.Unlock()
	b.observeRepository(repo, revision)
	return nil
}
func (b *Broker) advance(revision uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if revision > b.durable {
		b.durable = revision
	}
	b.drainPendingLocked()
}

// drainPendingLocked publishes queued events in enqueue order while their
// revisions are durable. The first failure stops the drain: the failed event
// and everything behind it stay queued, so a later event can never overtake
// an earlier retained one. Callers hold b.mu.
func (b *Broker) drainPendingLocked() {
	keep := b.pending[:0]
	failed := false
	for _, q := range b.pending {
		if !failed && q.revision <= b.durable {
			if err := b.publishLocked(q.envelope); err != nil {
				b.deliveryErr = err
				failed = true
				for s := range b.subscriptions {
					s.finishLocked(apicore.ResyncRequired())
				}
				keep = append(keep, q)
			}
		} else {
			keep = append(keep, q)
		}
	}
	for i := len(keep); i < len(b.pending); i++ {
		b.pending[i] = queued{}
	}
	b.pending = keep
}

// Enqueue releases an event only when this repository handle has observed a
// durable revision at least as large as revision. Backpressure is explicit.
func (b *Broker) Enqueue(ctx context.Context, revision string, e Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := decimal(revision)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.attached {
		return apicore.PreconditionFailed()
	}
	// The immediate path is only safe with an empty queue: while a retained
	// failure is pending, a durable event must queue behind it rather than
	// overtake it.
	if n <= b.durable && len(b.pending) == 0 {
		return b.publishLocked(e)
	}
	prepared, err := b.prepare(e)
	if err != nil {
		return err
	}
	if len(b.pending) >= b.options.PendingCapacity {
		return apicore.ResourceBusy()
	}
	b.pending = append(b.pending, queued{n, prepared})
	b.drainPendingLocked()
	return nil
}

func envelopePosition(e Envelope) uint64 {
	if e.position != 0 {
		return e.position
	}
	n, _ := decimal(e.Sequence)
	return n
}
func (b *Broker) observeRepository(repo repository.Repository, revision uint64) {
	if b.options.ChangeLogWatermark {
		snap, err := repo.Snapshot(context.Background())
		if err != nil {
			return
		}
		b.mu.Lock()
		sequence := b.watermark
		b.mu.Unlock()
		after := format(sequence)
		for {
			entries, next := snap.ChangeLog(after, 1000)
			for _, e := range entries {
				n, err := decimal(e.Sequence)
				if err == nil && n > sequence {
					sequence = n
				}
				after = e.Sequence
			}
			if next == "" {
				break
			}
		}
		err = snap.Err()
		snap.Close()
		if err != nil {
			return
		}
		b.mu.Lock()
		if sequence > b.watermark {
			b.watermark = sequence
		}
		b.mu.Unlock()
	}
	b.advance(revision)
}
