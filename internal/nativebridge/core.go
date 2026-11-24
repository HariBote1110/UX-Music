package nativebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"ux-music-sidecar/internal/apihttp"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

const (
	OK              int32  = 0
	Failed          int32  = 1
	Cancelled       int32  = 2
	NotStarted      int32  = -1
	ShuttingDown    int32  = -2
	RateLimited     int32  = -3
	Invalid         int32  = -4
	TimedOut        int32  = -5
	BufferTooSmall  int32  = -6
	DialogOpen      uint32 = 1
	DialogClose     uint32 = 2
	EventData       uint32 = 1
	EventClosed     uint32 = 2
	MaxRequestBytes        = 1 << 20
)

type InvokeRequest struct {
	RequestID   string          `json:"requestId"`
	OperationID string          `json:"operationId"`
	Input       json.RawMessage `json:"input"`
}

func DecodeRequest(b []byte) (InvokeRequest, error) {
	var r InvokeRequest
	if len(b) > MaxRequestBytes || json.Unmarshal(b, &r) != nil || r.RequestID == "" || r.OperationID == "" || len(r.Input) == 0 {
		return r, apicore.InvalidRequest()
	}
	return r, nil
}

type completionSuccess struct {
	RequestID string `json:"requestId"`
	OK        bool   `json:"ok"`
	Status    int    `json:"status"`
	Result    any    `json:"result"`
}
type completionFailure struct {
	RequestID string            `json:"requestId"`
	OK        bool              `json:"ok"`
	Error     apitypes.ApiError `json:"error"`
}

func EncodeCompletion(id string, r apicore.Result, e *apicore.APIError) ([]byte, int32) {
	if e != nil {
		status := Failed
		if e.Code == "cancelled" {
			status = Cancelled
		}
		b, _ := json.Marshal(completionFailure{id, false, e.ErrorDTO()})
		return b, status
	}
	b, err := json.Marshal(completionSuccess{id, true, r.Status, r.Body})
	if err != nil {
		return EncodeCompletion(id, apicore.Result{}, apicore.InternalError())
	}
	return b, OK
}

type Subscription interface {
	Next(context.Context) (events.Frame, error)
	Close()
	Done() <-chan struct{}
	Cursor() string
}

// BrokerSource adapts the concrete broker to the transport port.
type BrokerSource struct{ Broker *events.Broker }

func (b BrokerSource) Subscribe(ctx context.Context, r events.SubscribeRequest) (Subscription, error) {
	return b.Broker.Subscribe(ctx, r)
}

// EventSource keeps the transport independent of HTTP and broker ownership.
type EventSource interface {
	Subscribe(context.Context, events.SubscribeRequest) (Subscription, error)
}
type Options struct {
	Uploads           apihttp.UploadSink
	Bytes             apihttp.ByteSource
	Workers, Capacity int
	Completion        func(uint64, int32, []byte)
	Event             func(uint64, uint32, []byte)
	Dialog            func(uint64, uint32, []byte)
}
type pendingCall struct {
	body       []byte
	request    InvokeRequest
	handle     uint64
	ctx        context.Context
	cancel     context.CancelFunc
	dialog     *pendingDialog
	completion func(uint64, int32, []byte)
}
type delivery struct {
	run  func()
	done chan struct{}
}
type subscriptionCall struct{ cancel context.CancelFunc }

type Core struct {
	dispatcher    *apicore.Dispatcher
	source        EventSource
	mu            sync.Mutex
	options       Options
	stopping      bool
	calls         map[uint64]*pendingCall
	jobs          chan *pendingCall
	deliveries    chan delivery
	workers       sync.WaitGroup
	subscriptions sync.WaitGroup
	subs          map[uint64]*subscriptionCall
	shutdownOnce  sync.Once
	done          chan struct{}
	delivered     chan struct{}
}

func NewCore(d *apicore.Dispatcher, source EventSource, o Options) *Core {
	if o.Workers <= 0 {
		o.Workers = 8
	}
	if o.Capacity <= 0 {
		o.Capacity = 64
	}
	c := &Core{dispatcher: d, source: source, options: o, calls: map[uint64]*pendingCall{}, subs: map[uint64]*subscriptionCall{}, jobs: make(chan *pendingCall, o.Capacity), deliveries: make(chan delivery, o.Workers+o.Capacity), done: make(chan struct{}), delivered: make(chan struct{})}
	go func() {
		defer close(c.delivered)
		for item := range c.deliveries {
			func() { defer close(item.done); defer func() { _ = recover() }(); item.run() }()
		}
	}()
	for i := 0; i < o.Workers; i++ {
		c.workers.Add(1)
		go func() {
			defer c.workers.Done()
			for call := range c.jobs {
				c.execute(call)
			}
		}()
	}
	return c
}
func (c *Core) deliver(f func())                     { d := delivery{f, make(chan struct{})}; c.deliveries <- d; <-d.done }
func (c *Core) Invoke(b []byte, handle uint64) int32 { return c.invoke(b, nil, handle) }

// InvokeUpload carries binary bytes separately from the contract JSON input.
func (c *Core) InvokeUpload(b, body []byte, handle uint64) int32 {
	r, e := DecodeRequest(b)
	if e != nil || r.OperationID != "writeUpload" {
		return Invalid
	}
	return c.invoke(b, append([]byte{}, body...), handle)
}
func (c *Core) invoke(b, body []byte, handle uint64) int32 {
	r, err := DecodeRequest(b)
	if err != nil {
		return Invalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return ShuttingDown
	}
	if c.options.Completion == nil {
		return Invalid
	}
	if c.subs[handle] != nil {
		return Invalid
	}
	if _, ok := c.calls[handle]; ok {
		return Invalid
	}
	for _, call := range c.calls {
		if call.request.RequestID == r.RequestID {
			return Invalid
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	call := &pendingCall{body: body, request: r, handle: handle, ctx: ctx, cancel: cancel, completion: c.options.Completion}
	c.calls[handle] = call
	select {
	case c.jobs <- call:
		return OK
	default:
		delete(c.calls, handle)
		cancel()
		return RateLimited
	}
}
func (c *Core) execute(call *pendingCall) {
	r, e := c.dispatch(call)
	c.closeDialog(call)
	b, status := EncodeCompletion(call.request.RequestID, r, e)
	c.deliver(func() { call.completion(call.handle, status, b) })
	c.mu.Lock()
	delete(c.calls, call.handle)
	c.mu.Unlock()
	call.cancel()
}
func (c *Core) dispatch(call *pendingCall) (apicore.Result, *apicore.APIError) {
	if call.ctx.Err() != nil {
		return apicore.Result{}, apicore.Cancelled()
	}
	var complete apicore.Handler
	if call.body != nil && c.options.Uploads != nil {
		call.ctx = apihttp.WithUploadTransfer(call.ctx)
		complete = func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
			return c.options.Uploads.Write(ctx, r, bytes.NewReader(call.body))
		}
	}
	return c.dispatcher.InvokeWithCompletion(call.ctx, apicore.Request{RequestID: call.request.RequestID, OperationID: call.request.OperationID, Input: call.request.Input, Transport: "bridge", Principal: apicore.LocalPrincipal()}, complete)
}

func (c *Core) Cancel(handle uint64) int32 {
	c.mu.Lock()
	if sub := c.subs[handle]; sub != nil {
		sub.cancel()
	}
	call := c.calls[handle]
	if call != nil {
		call.cancel()
		c.dispatcher.Cancel(apicore.LocalPrincipal(), call.request.RequestID)
	}
	c.mu.Unlock()
	return OK
}
func (c *Core) SetCompletionHandler(cb func(uint64, int32, []byte)) int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return ShuttingDown
	}
	c.options.Completion = cb
	return OK
}
func (c *Core) SetEventHandler(cb func(uint64, uint32, []byte)) int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return ShuttingDown
	}
	c.options.Event = cb
	return OK
}
func (c *Core) SetDialogHandler(cb func(uint64, uint32, []byte)) int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return ShuttingDown
	}
	c.options.Dialog = cb
	return OK
}
func (c *Core) Shutdown(timeout time.Duration) int32 {
	c.shutdownOnce.Do(func() {
		c.mu.Lock()
		c.stopping = true
		for _, call := range c.calls {
			call.cancel()
		}
		for _, sub := range c.subs {
			sub.cancel()
		}
		close(c.jobs)
		c.mu.Unlock()
		go func() {
			c.workers.Wait()
			c.subscriptions.Wait()
			close(c.deliveries)
			<-c.delivered
			c.mu.Lock()
			c.options.Completion = nil
			c.options.Event = nil
			c.options.Dialog = nil
			c.mu.Unlock()
			close(c.done)
		}()
	})
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.done:
		return OK
	case <-timer.C:
		<-c.done
		return TimedOut
	}
}

type pendingDialog struct {
	result   chan json.RawMessage
	once     sync.Once
	closed   chan struct{}
	opened   chan struct{}
	callback func(uint64, uint32, []byte)
}

// RequestDialog is called by a registered userInteraction handler.
func (c *Core) RequestDialog(ctx context.Context, id string, input json.RawMessage) (json.RawMessage, error) {
	c.mu.Lock()
	var call *pendingCall
	for _, v := range c.calls {
		if v.dialog != nil {
			c.mu.Unlock()
			return nil, apicore.ResourceBusy()
		}
		if v.request.RequestID == id {
			call = v
		}
	}
	if call == nil || c.stopping || ctx.Err() != nil {
		c.mu.Unlock()
		return nil, apicore.Cancelled()
	}
	cb := c.options.Dialog
	if cb == nil {
		c.mu.Unlock()
		return nil, apicore.CapabilityUnavailable()
	}
	p := &pendingDialog{result: make(chan json.RawMessage, 1), closed: make(chan struct{}), opened: make(chan struct{}), callback: cb}
	call.dialog = p
	c.mu.Unlock()
	c.deliver(func() { cb(call.handle, DialogOpen, input) })
	close(p.opened)
	defer c.closeDialog(call)
	select {
	case <-ctx.Done():
		// A result delivered in the same window as the cancellation is
		// real user input, not a race to lose: prefer it over the error.
		select {
		case b := <-p.result:
			return b, nil
		default:
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, apicore.DeadlineExceeded()
		}
		return nil, apicore.Cancelled()
	case b := <-p.result:
		return b, nil
	}
}
func (c *Core) closeDialog(call *pendingCall) {
	c.mu.Lock()
	p := call.dialog
	c.mu.Unlock()
	if p == nil {
		return
	}
	<-p.opened
	p.once.Do(func() {
		c.deliver(func() {
			p.callback(call.handle, DialogClose, nil)
		})
		close(p.closed)
	})
	<-p.closed
	c.mu.Lock()
	if call.dialog == p {
		call.dialog = nil
	}
	c.mu.Unlock()
}
func (c *Core) DialogResult(handle uint64, b []byte) int32 {
	if !json.Valid(b) || len(b) > MaxRequestBytes {
		return Invalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	call := c.calls[handle]
	if call == nil || call.dialog == nil || call.ctx.Err() != nil {
		return Invalid
	}
	select {
	case call.dialog.result <- append(json.RawMessage(nil), b...):
		return OK
	default:
		return Invalid
	}
}
func (c *Core) Subscribe(ctx context.Context, r events.SubscribeRequest, handle uint64) error {
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return apicore.NotStarted()
	}
	if c.source == nil {
		c.mu.Unlock()
		return apicore.CapabilityUnavailable()
	}
	if c.subs[handle] != nil {
		c.mu.Unlock()
		return apicore.ResourceBusy()
	}
	if len(c.subs) >= c.options.Capacity {
		c.mu.Unlock()
		return apicore.RateLimited()
	}
	ctx, cancel := context.WithCancel(ctx)
	state := &subscriptionCall{cancel: cancel}
	c.subs[handle] = state
	c.subscriptions.Add(1)
	c.mu.Unlock()
	cleanup := func() { cancel(); c.mu.Lock(); delete(c.subs, handle); c.mu.Unlock(); c.subscriptions.Done() }
	r.Principal = apicore.LocalPrincipal()
	sub, e := c.source.Subscribe(ctx, r)
	if e != nil {
		cleanup()
		return e
	}
	go func() {
		defer cleanup()
		defer sub.Close()
		for {
			frame, e := sub.Next(ctx)
			if e != nil {
				c.event(handle, EventClosed, nil)
				return
			}
			if frame.Error != nil {
				b, _ := json.Marshal(frame.Error.ToDTO(""))
				c.event(handle, EventClosed, b)
				return
			}
			b, e := json.Marshal(frame.Envelope)
			if e != nil {
				c.event(handle, EventClosed, nil)
				return
			}
			c.event(handle, EventData, b)
		}
	}()
	return nil
}
func (c *Core) event(h uint64, a uint32, b []byte) {
	c.deliver(func() {
		c.mu.Lock()
		cb := c.options.Event
		c.mu.Unlock()
		if cb != nil {
			cb(h, a, b)
		}
	})
}
func (c *Core) Unsubscribe(handle uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.subs[handle]; s != nil {
		s.cancel()
	}
}
