package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	ok           int32 = 0
	failed       int32 = 1
	cancelled    int32 = 2
	notStarted   int32 = -1
	shuttingDown int32 = -2
	rateLimited  int32 = -3
	invalid      int32 = -4
	timedOut     int32 = -5
)

type callRequest struct {
	APIMajor   int                        `json:"apiMajor"`
	RequestID  string                     `json:"requestId"`
	Operation  string                     `json:"operation"`
	Payload    map[string]json.RawMessage `json:"payload"`
	DeadlineAt string                     `json:"deadlineAt,omitempty"`
}
type completion func(uint64, int32, []byte)
type call struct {
	request callRequest
	handle  uint64
	ctx     context.Context
	cancel  context.CancelFunc
	cb      completion
	ms      int
}
type pool struct {
	mu                sync.Mutex
	workers, capacity int
	started, stopping bool
	queue             chan *call
	calls             map[uint64]*call
	done              chan struct{}
}

func newPool(workers, capacity int) *pool { return &pool{workers: workers, capacity: capacity} }
func (p *pool) start() int32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started {
		if p.stopping {
			return shuttingDown
		}
		return ok
	}
	p.started = true
	p.stopping = false
	p.queue = make(chan *call, p.capacity)
	p.calls = make(map[uint64]*call)
	p.done = make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < p.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range p.queue {
				p.execute(c)
			}
		}()
	}
	done := p.done
	go func() { wg.Wait(); close(done) }()
	return ok
}
func parseRequest(data []byte) (callRequest, int, time.Time, bool) {
	var r callRequest
	if json.Unmarshal(data, &r) != nil || r.APIMajor != 1 || !validUUID(r.RequestID) || r.Payload == nil {
		return r, 0, time.Time{}, false
	}
	ms := 0
	switch r.Operation {
	case "echo", "fail":
	case "sleep":
		raw, exists := r.Payload["ms"]
		if !exists || json.Unmarshal(raw, &ms) != nil || ms < 0 || ms > 60000 {
			return r, 0, time.Time{}, false
		}
	default:
		return r, 0, time.Time{}, false
	}
	var d time.Time
	if r.DeadlineAt != "" {
		var err error
		d, err = time.Parse(time.RFC3339Nano, r.DeadlineAt)
		if err != nil {
			return r, 0, d, false
		}
	}
	return r, ms, d, true
}
func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range []byte(s) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
func (p *pool) invoke(data []byte, h uint64, cb completion) int32 {
	r, ms, d, valid := parseRequest(data)
	if !valid || cb == nil {
		return invalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started {
		return notStarted
	}
	if p.stopping {
		return shuttingDown
	}
	if _, exists := p.calls[h]; exists {
		return invalid
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !d.IsZero() {
		cancel()
		ctx, cancel = context.WithDeadline(context.Background(), d)
	}
	c := &call{r, h, ctx, cancel, cb, ms}
	select {
	case p.queue <- c:
		p.calls[h] = c
		return ok
	default:
		cancel()
		return rateLimited
	}
}
func (p *pool) cancel(h uint64) int32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.calls[h]; c != nil {
		c.cancel()
	}
	return ok
}
func (p *pool) execute(c *call) {
	status, code := ok, ""
	if c.request.Operation == "sleep" {
		timer := time.NewTimer(time.Duration(c.ms) * time.Millisecond)
		select {
		case <-c.ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	if err := c.ctx.Err(); err != nil {
		status = cancelled
		code = "cancelled"
		if errors.Is(err, context.DeadlineExceeded) {
			status = failed
			code = "deadline_exceeded"
		}
	} else if c.request.Operation == "fail" {
		status = failed
		code = "internal_error"
	}
	response := map[string]any{"apiMajor": 1, "requestId": c.request.RequestID}
	if status == ok {
		response["kind"] = "success"
		response["operation"] = c.request.Operation
		response["result"] = c.request.Payload
	} else {
		response["kind"] = "failure"
		response["error"] = map[string]any{"code": code, "message": code, "retryable": false}
	}
	data, _ := json.Marshal(response)
	c.cb(c.handle, status, data)
	c.cancel()
	p.mu.Lock()
	delete(p.calls, c.handle)
	p.mu.Unlock()
}
func (p *pool) shutdown(timeout time.Duration) int32 {
	p.mu.Lock()
	if !p.started {
		p.mu.Unlock()
		return ok
	}
	if !p.stopping {
		p.stopping = true
		for _, c := range p.calls {
			c.cancel()
		}
		close(p.queue)
	}
	done := p.done
	p.mu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	result := ok
	select {
	case <-done:
	case <-timer.C:
		result = timedOut
		<-done
	}
	p.mu.Lock()
	// A concurrent shutdown must not reset a subsequent start.
	if p.done == done {
		p.started = false
	}
	p.mu.Unlock()
	return result
}
