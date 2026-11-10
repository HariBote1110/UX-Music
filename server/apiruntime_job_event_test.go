package server

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

// syncLogBuffer collects slog output written from the job notifier goroutine.
type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// eventFeatureScopeSet reads the FeatureScope enum from the registry spec, the
// same set that event envelopes accept, plus the always-valid "local" scope.
func eventFeatureScopeSet(t *testing.T) map[string]bool {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{"local": true}
	for _, v := range doc.Components.Schemas["FeatureScope"].Value.Enum {
		set[v.(string)] = true
	}
	return set
}

func TestJobEventScopeResolvesToEventScopeForEveryJobOperation(t *testing.T) {
	valid := eventFeatureScopeSet(t)
	// Explicit exceptions: job operations that have no event-valid scope. Empty
	// today; any entry here must be reported.
	exceptions := map[string]bool{}
	jobs := 0
	for _, op := range registry.Operations {
		if op.CallClass != registry.Job {
			continue
		}
		jobs++
		scope, ok := jobEventScope(op)
		if !ok {
			if !exceptions[op.ID] {
				t.Errorf("job operation %s has no event-valid scope (scopes=%v)", op.ID, op.Scopes)
			}
			continue
		}
		if !valid[scope] {
			t.Errorf("job operation %s resolves to scope %q, which events do not accept", op.ID, scope)
		}
		if op.ID == "discoverDevices" && scope != "local" {
			t.Errorf("discoverDevices resolves to %q; want local so the event stays local-only", scope)
		}
	}
	if jobs == 0 {
		t.Fatal("registry has no job operations")
	}
}

func TestDiscoverDevicesJobEventIsDeliveredWithoutPublicationError(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	var logs syncLogBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	runtimeData(t)
	a := &App{ctx: context.Background()}
	a.startAPIRuntime(a.ctx)
	if a.apiRuntime == nil {
		t.Fatal("runtime was not constructed")
	}
	t.Cleanup(a.apiRuntime.Close)
	r := a.apiRuntime

	identity := invokeRuntime(t, r, "getIdentity", "job-event-identity", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Identity)
	owner := apicore.LocalPrincipal()
	owner.DeviceID = identity.DeviceId
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sub, err := r.Broker.Subscribe(ctx, events.SubscribeRequest{Principal: owner, Topics: []string{"jobs"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	timeout := 1000
	invokeRuntime(t, r, "discoverDevices", "job-event-discover", apitypes.DiscoverDevicesRequest{Body: apitypes.DiscoveryRequest{TimeoutMilliseconds: &timeout}})

	for {
		frame, err := sub.Next(ctx)
		if err != nil {
			t.Fatalf("no jobs.completed event delivered: %v\nlog:\n%s", err, logs.String())
		}
		if frame.Error != nil {
			t.Fatalf("job event frame error: %+v", frame.Error)
		}
		if frame.Envelope.Kind == "jobs.completed" {
			break
		}
	}
	if out := logs.String(); strings.Contains(out, "job event publication failed") {
		t.Fatalf("job event publication failed:\n%s", out)
	}
}

