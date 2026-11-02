package nativebridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

// Deprecated: removed in Phase 5 cutover
var ErrNoDialogHandler = errors.New("no dialog handler")
var nextDialogID atomic.Uint64

type dialogResult struct {
	Paths     []string `json:"paths"`
	Cancelled bool     `json:"cancelled"`
	Error     string   `json:"error"`
}

// Deprecated: removed in Phase 5 cutover
type DialogBroker struct {
	mu        sync.Mutex
	pending   map[uint64]chan dialogResult
	send      func(uint64, string, []byte)
	available func() bool
}

// Deprecated: removed in Phase 5 cutover
func NewDialogBroker(send func(uint64, string, []byte), available func() bool) *DialogBroker {
	return &DialogBroker{pending: make(map[uint64]chan dialogResult), send: send, available: available}
}

// Deprecated: removed in Phase 5 cutover
func (b *DialogBroker) Request(ctx context.Context, kind string, opts any) ([]string, error) {
	if b.send == nil || b.available == nil || !b.available() {
		return nil, ErrNoDialogHandler
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	optsJSON, err := json.Marshal(opts)
	if err != nil {
		return nil, err
	}
	ch := make(chan dialogResult, 1)
	b.mu.Lock()
	id := nextDialogID.Add(1)
	b.pending[id] = ch
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.pending, id); b.mu.Unlock() }()
	b.send(id, kind, optsJSON)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result.Error != "" {
			return nil, errors.New(result.Error)
		}
		if result.Cancelled {
			return nil, nil
		}
		return result.Paths, nil
	}
}

// Deprecated: removed in Phase 5 cutover
func (b *DialogBroker) Resolve(id uint64, resultJSON []byte) {
	var result dialogResult
	if err := json.Unmarshal(resultJSON, &result); err != nil {
		result.Error = fmt.Sprintf("invalid dialog response: %v", err)
	}
	b.mu.Lock()
	ch, ok := b.pending[id]
	if ok {
		delete(b.pending, id)
	}
	b.mu.Unlock()
	if ok {
		ch <- result
	}
}
