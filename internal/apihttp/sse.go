package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

type Subscription interface {
	Next(context.Context) (events.Frame, error)
	Close()
	Done() <-chan struct{}
	Cursor() string
}
type EventSource interface {
	Subscribe(context.Context, events.SubscribeRequest) (Subscription, error)
}

// BrokerSource adapts the concrete broker return type to the transport port.
type BrokerSource struct{ Broker *events.Broker }

func (b BrokerSource) Subscribe(ctx context.Context, r events.SubscribeRequest) (Subscription, error) {
	return b.Broker.Subscribe(ctx, r)
}
func (h *Router) serveEvents(w http.ResponseWriter, r *http.Request, req *apicore.Request) {
	if h.options.Events == nil {
		writeFailure(w, r, apicore.DependencyUnavailable())
		return
	}
	var input struct {
		Query struct {
			Topics           []string      `json:"topics"`
			Cursor           string        `json:"cursor"`
			EngineInstanceID string        `json:"engineInstanceId"`
			Lanes            []events.Lane `json:"lanes"`
		} `json:"query"`
	}
	if json.Unmarshal(req.Input, &input) != nil {
		writeFailure(w, r, apicore.InternalError())
		return
	}
	lanes := []events.Lane{events.Invalidation, events.Progress, events.Directive}
	if len(input.Query.Lanes) > 0 {
		lanes = input.Query.Lanes
	}
	sub, e := h.options.Events.Subscribe(r.Context(), events.SubscribeRequest{Principal: req.Principal, Topics: input.Query.Topics, Lanes: lanes, After: input.Query.Cursor, EngineInstanceID: input.Query.EngineInstanceID})
	if e != nil {
		writeFailure(w, r, apiError(e))
		return
	}
	defer sub.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	controller := http.NewResponseController(w)
	stopped := make(chan struct{})
	exited := make(chan struct{})
	defer func() { close(stopped); <-exited }()
	go func() {
		defer close(exited)
		select {
		case <-sub.Done():
			// Allow a terminal frame through, but bound an already stalled write.
			_ = controller.SetWriteDeadline(time.Now().Add(time.Second))
		case <-stopped:
		}
	}()
	if controller.Flush() != nil {
		return
	}
	// Next observes a deadline, so heartbeat delivery needs no reader goroutine.
	nextBeat := time.Now().Add(h.options.HeartbeatInterval)
	for {
		ctx, cancel := context.WithDeadline(r.Context(), nextBeat)
		frame, err := sub.Next(ctx)
		cancel()
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			if _, e = fmt.Fprint(w, ": heartbeat\n\n"); e != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
			nextBeat = time.Now().Add(h.options.HeartbeatInterval)
			continue
		}
		if err != nil {
			return
		}
		if frame.Error != nil {
			raw, err := json.Marshal(frame.Error.ToDTO(req.RequestID))
			if err != nil {
				return
			}
			if _, e = fmt.Fprintf(w, "event: error\ndata: %s\n\n", raw); e == nil {
				_ = controller.Flush()
			}
			return
		}
		if frame.Envelope == nil {
			return
		}
		envelope := frame.Envelope
		cursor := sub.Cursor()
		if envelope.Cursor != nil {
			cursor = *envelope.Cursor
		}
		raw, err := json.Marshal(envelope)
		if err != nil {
			return
		}
		if _, e = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", cursor, envelope.Lane, raw); e != nil {
			return
		}
		if controller.Flush() != nil {
			return
		}
		// Busy subscriptions must still emit heartbeats.
		if !time.Now().Before(nextBeat) {
			if _, e = fmt.Fprint(w, ": heartbeat\n\n"); e != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
			nextBeat = time.Now().Add(h.options.HeartbeatInterval)
		}
	}
}
