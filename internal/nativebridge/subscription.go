package nativebridge

import (
	"context"
	"encoding/json"
	"strconv"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

// DecodeSubscription accepts the EventSubscription body from the contract.
func DecodeSubscription(b []byte) (events.SubscribeRequest, error) {
	var v apitypes.EventSubscription
	if len(b) > MaxRequestBytes || json.Unmarshal(b, &v) != nil || len(v.Topics) == 0 {
		return events.SubscribeRequest{}, apicore.InvalidRequest()
	}
	r := events.SubscribeRequest{Principal: apicore.LocalPrincipal(), Topics: v.Topics}
	if v.Cursor != nil {
		r.After = *v.Cursor
	}
	if v.EngineInstanceId != nil {
		r.EngineInstanceID = *v.EngineInstanceId
	}
	if v.Lanes != nil {
		for _, lane := range *v.Lanes {
			r.Lanes = append(r.Lanes, events.Lane(lane))
		}
	}
	return r, nil
}

// OpenSubscription can be registered as the bridge subscribeEvents handler.
// The subscription outlives the initiating invoke and is closed by Cancel or Shutdown.
func (c *Core) OpenSubscription(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
	var input struct {
		Query json.RawMessage `json:"query"`
	}
	if json.Unmarshal(r.Input, &input) != nil {
		return apicore.Result{}, apicore.InvalidRequest()
	}
	request, e := DecodeSubscription(input.Query)
	if e != nil {
		return apicore.Result{}, e
	}
	c.mu.Lock()
	var call *pendingCall
	for _, v := range c.calls {
		if v.request.RequestID == r.RequestID {
			call = v
			break
		}
	}
	c.mu.Unlock()
	if call == nil || ctx.Err() != nil {
		return apicore.Result{}, apicore.Cancelled()
	}
	if e = c.Subscribe(context.Background(), request, call.handle); e != nil {
		return apicore.Result{}, e
	}
	if ctx.Err() != nil {
		c.Unsubscribe(call.handle)
		return apicore.Result{}, apicore.Cancelled()
	}
	return apicore.Result{Status: 200, Body: map[string]string{"subscriptionId": strconv.FormatUint(call.handle, 10)}}, nil
}
