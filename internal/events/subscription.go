package events

import (
	"context"
	"io"

	"ux-music-sidecar/internal/apicore"
)

// Subscription exposes pull-based frames without transport framing. Each lane
// has its own bound. Overflow discards buffered frames and returns one terminal
// resync frame, then EOF. Clients must also treat an abrupt disconnect as resync.
type Subscription struct {
	broker         *Broker
	request        SubscribeRequest
	binding        string
	invalidations  []Envelope
	directives     []Envelope
	progress       map[string]Envelope
	notify         chan struct{}
	done           chan struct{}
	stop           func() bool
	closed         bool
	terminal       *apicore.APIError
	cursor         string
	watermark      uint64
	changeSequence uint64
}

func (s *Subscription) accepts(e Envelope) bool {
	topic := false
	for _, t := range s.request.Topics {
		topic = topic || t == *e.Topic
	}
	lane := false
	for _, l := range s.request.Lanes {
		lane = lane || l == e.Lane
	}
	if !topic || !lane {
		return false
	}
	p := s.request.Principal
	if *e.Topic == "jobs" && p.Kind != apicore.Local && (p.DeviceID != e.OwnerDeviceID || !p.Scopes.Has(e.RequiredScope)) {
		return false
	}
	if e.Lane == Directive {
		d, _ := e.Payload.AsPlaybackDirective()
		if d.EngineInstanceId != s.request.EngineInstanceID {
			return false
		}
		if p.Kind != apicore.Local && d.TargetDeviceId != p.DeviceID {
			return false
		}
	}
	return true
}
func progressKey(e Envelope) string { return *e.Topic + "\x00" + e.Kind + "\x00" + e.ResourceId }
func (s *Subscription) wakeLocked() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}
func (s *Subscription) enqueueLocked(e Envelope) {
	if s.closed {
		return
	}
	switch e.Lane {
	case Invalidation:
		if len(s.invalidations) >= s.broker.options.InvalidationCapacity {
			s.finishLocked(apicore.ResyncRequired())
			return
		}
		s.invalidations = append(s.invalidations, e)
	case Directive:
		if len(s.directives) >= s.broker.options.DirectiveCapacity {
			s.finishLocked(apicore.ResyncRequired())
			return
		}
		s.directives = append(s.directives, e)
	case Progress:
		key := progressKey(e)
		if _, ok := s.progress[key]; !ok && len(s.progress) >= s.broker.options.ProgressCapacity {
			oldest := ""
			var minimum uint64
			for k, v := range s.progress {
				n := envelopePosition(v)
				if oldest == "" || n < minimum {
					oldest = k
					minimum = n
				}
			}
			delete(s.progress, oldest)
		}
		s.progress[key] = e
	}
	s.wakeLocked()
}
func (s *Subscription) finishLocked(err *apicore.APIError) {
	if s.closed {
		return
	}
	s.closed = true
	s.terminal = err
	s.invalidations = nil
	s.directives = nil
	s.progress = nil
	delete(s.broker.subscriptions, s)
	close(s.done)
	if s.stop != nil {
		s.stop()
	}
	s.wakeLocked()
}
func (s *Subscription) Close()                { s.broker.mu.Lock(); defer s.broker.mu.Unlock(); s.finishLocked(nil) }
func (s *Subscription) Done() <-chan struct{} { return s.done }
func (s *Subscription) Cursor() string {
	s.broker.mu.Lock()
	defer s.broker.mu.Unlock()
	// A finished subscription keeps the cursor of its last delivered frame:
	// advancing it here would let a resync-required client persist a cursor
	// past frames that were dropped when the subscription ended.
	if !s.closed && s.broker.options.ChangeLogWatermark && len(s.invalidations) == 0 && len(s.directives) == 0 && len(s.progress) == 0 {
		s.watermark = s.broker.sequence
		s.changeSequence = s.broker.watermark
		s.cursor = s.broker.cursor(s.watermark, s.binding)
	}
	return s.cursor
}

// Next returns queued lanes in sequence order. Only one consumer should call
// Next; an older pending directive may be retried with the current watermark.
func (s *Subscription) Next(ctx context.Context) (Frame, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Frame{}, err
		}
		b := s.broker
		b.mu.Lock()
		if s.terminal != nil {
			err := s.terminal
			s.terminal = nil
			b.mu.Unlock()
			return Frame{Error: err}, nil
		}
		if s.closed {
			b.mu.Unlock()
			return Frame{}, io.EOF
		}
		var best Envelope
		var sequence uint64
		source := ""
		key := ""
		consider := func(e Envelope, from, k string) {
			n := envelopePosition(e)
			if source == "" || n < sequence {
				best = e
				sequence = n
				source = from
				key = k
			}
		}
		if len(s.invalidations) > 0 {
			consider(s.invalidations[0], "invalidation", "")
		}
		if len(s.directives) > 0 {
			consider(s.directives[0], "directive", "")
		}
		for k, e := range s.progress {
			consider(e, "progress", k)
		}
		if source != "" {
			switch source {
			case "invalidation":
				s.invalidations[0] = Envelope{}
				s.invalidations = s.invalidations[1:]
			case "directive":
				s.directives[0] = Envelope{}
				s.directives = s.directives[1:]
			case "progress":
				delete(s.progress, key)
			}
			if sequence < s.watermark {
				sequence = s.watermark
			}
			s.watermark = sequence
			publicSequence := sequence
			if b.options.ChangeLogWatermark {
				publicSequence, _ = decimal(best.Sequence)
				publicSequence = max(publicSequence, s.changeSequence)
				s.changeSequence = publicSequence
			}
			s.cursor = b.cursorAt(sequence, publicSequence, s.binding)
			e := copyEnvelope(best).EventEnvelope
			c := s.cursor
			e.Cursor = &c
			b.mu.Unlock()
			return Frame{Envelope: &e}, nil
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		case <-s.notify:
		}
	}
}
