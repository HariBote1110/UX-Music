package apicore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"
)

type Options struct {
	Capabilities      CapabilityProvider
	Envelope          EnvelopeSource
	Clock             func() time.Time
	ValidateResponses bool
	Headless          bool
}

type Dispatcher struct {
	options          Options
	operations       map[string]operation
	mu               sync.Mutex
	handlers         map[string]Handler
	inFlight         map[flightKey]*flight
	deadlineOverride func(time.Duration) time.Duration
}

func NewDispatcher(opts Options) (*Dispatcher, error) {
	c, err := loadContract()
	if err != nil {
		return nil, err
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	return &Dispatcher{options: opts, operations: c.operations, handlers: map[string]Handler{}, inFlight: map[flightKey]*flight{}}, nil
}

func (d *Dispatcher) Register(opID string, h Handler) error {
	if _, ok := d.operations[opID]; !ok {
		return fmt.Errorf("unknown operation %q", opID)
	}
	if h == nil {
		return errors.New("nil handler")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.handlers[opID]; ok {
		return fmt.Errorf("duplicate operation %q", opID)
	}
	d.handlers[opID] = h
	return nil
}

func (d *Dispatcher) Invoke(ctx context.Context, r Request) (Result, *APIError) {
	return d.invoke(ctx, r, nil)
}

// InvokeWithCompletion runs a transport hand-off after the registered handler
// succeeds, within the same deadline and response metadata boundary.
func (d *Dispatcher) InvokeWithCompletion(ctx context.Context, r Request, complete Handler) (Result, *APIError) {
	return d.invoke(ctx, r, complete)
}

func (d *Dispatcher) invoke(ctx context.Context, r Request, complete Handler) (Result, *APIError) {
	op, ok := d.operations[r.OperationID]
	if !ok {
		return Result{}, NotFound()
	}
	if !slices.Contains(op.Transports, r.Transport) {
		return Result{}, NotFound()
	}
	if err := authorise(r.Principal, op); err != nil {
		return Result{}, err
	}
	d.mu.Lock()
	h := d.handlers[r.OperationID]
	d.mu.Unlock()
	if err := d.availability(op, h, d.options.Capabilities); err != nil {
		return Result{}, err
	}
	value, err := validateInput(op, r.Input)
	if err != nil {
		return Result{}, err
	}
	if complete != nil {
		registered := h
		h = func(ctx context.Context, request *Request) (Result, error) {
			if result, err := registered(ctx, request); err != nil {
				return result, err
			}
			return complete(ctx, request)
		}
	}
	duration := d.callDuration(op, value)
	if d.deadlineOverride != nil && duration > 0 {
		duration = d.deadlineOverride(duration)
	}
	callCtx, cancel := context.WithCancel(ctx)
	if duration > 0 {
		cancel()
		callCtx, cancel = context.WithTimeout(ctx, duration)
	}
	defer cancel()
	requestID := r.RequestID
	if requestID == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return Result{}, InternalError()
		}
		requestID = hex.EncodeToString(id[:])
	}
	key := flightKey{principal: principalKey(r.Principal), requestID: requestID}
	if key.principal != "" {
		d.mu.Lock()
		if _, exists := d.inFlight[key]; exists {
			d.mu.Unlock()
			return Result{}, ResourceBusy()
		}
		d.inFlight[key] = &flight{cancel: cancel, cancellable: r.RequestID != ""}
		d.mu.Unlock()
	}
	// Preserve anonymous cancellation semantics while giving enveloped requests
	// the generated identifier already used for in-flight tracking.
	if d.options.Envelope != nil && len(op.envelopes) > 0 {
		r.RequestID = requestID
	}
	type completion struct {
		result Result
		err    *APIError
	}
	done := make(chan completion, 1)
	if callCtx.Err() == nil {
		go func() { result, err := d.execute(callCtx, h, &r, op); done <- completion{result, err} }()
	}
	var out completion
	select {
	case out = <-done:
	case <-callCtx.Done():
	}
	// Completion and Cancel share this lock, so a late Cancel cannot alter the outcome.
	d.mu.Lock()
	if key.principal != "" {
		delete(d.inFlight, key)
	}
	cause := callCtx.Err()
	d.mu.Unlock()
	if cause == context.DeadlineExceeded {
		return Result{}, DeadlineExceeded()
	}
	if cause != nil {
		return Result{}, Cancelled()
	}
	return out.result, out.err
}

func (d *Dispatcher) execute(ctx context.Context, h Handler, r *Request, op operation) (result Result, apiError *APIError) {
	defer func() {
		if recover() != nil {
			result = Result{}
			apiError = InternalError()
		}
	}()
	var watermark string
	if d.options.Envelope != nil && len(op.envelopes) > 0 {
		var err error
		watermark, err = d.options.Envelope.Watermark(ctx)
		if err != nil {
			return Result{}, InternalError()
		}
	}
	result, err := h(ctx, r)
	if err != nil {
		var typed *APIError
		// A typed nil *APIError returned as an error is a handler bug, not a
		// success: errors.As matches it and would hand back a nil error.
		if errors.As(err, &typed) && typed != nil {
			return Result{}, typed
		}
		return Result{}, InternalError()
	}
	output := op.output
	validate := d.options.ValidateResponses
	if d.options.Envelope != nil {
		status := result.Status
		if status == 0 {
			status = op.SuccessStatus
		}
		output = op.envelopes[strconv.Itoa(status)]
		// Stream and byte-transfer hand-offs have no JSON success envelope.
		validate = validate && output != nil
		if output != nil {
			cursor, err := d.options.Envelope.SnapshotCursor(ctx)
			if err != nil {
				return Result{}, InternalError()
			}
			result.Body = ResponseEnvelope{APIMajor: 1, RequestID: r.RequestID, Operation: op.ID, Result: result.Body, SnapshotCursor: cursor, EventWatermark: watermark}
		}
	}
	if validate {
		raw, err := json.Marshal(result.Body)
		if err == nil {
			var value any
			value, err = decodeJSON(raw)
			if err == nil {
				err = output.VisitJSON(value)
			}
		}
		if err != nil {
			slog.Error("Response contract validation failed", "operation", op.ID, "requestId", r.RequestID, "detail", err)
			return Result{}, InternalError()
		}
	}
	return result, nil
}
