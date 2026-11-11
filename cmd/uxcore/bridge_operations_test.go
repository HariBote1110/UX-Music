package main

import (
	"context"
	"slices"
	"testing"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

// Every operation whose contract declares the `bridge` transport must be served by the in-process runtime
// that the Mac app's c-archive exposes. GUI-only operations are excluded: they are unavailable headless by design.
func TestBridgeOperationsAreServedInProcess(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	r, err := server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{Headless: true, DataDir: config.GetUserDataPath()})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	caller := apicore.Request{Transport: "bridge", Principal: apicore.LocalPrincipal()}
	capabilities := apicore.BuildCapabilities(r.Dispatcher, nil, "", caller)
	byID := map[string]string{}
	for _, op := range capabilities.Operations {
		reason := ""
		if op.UnavailableReason != nil {
			reason = string(op.UnavailableReason.Code)
		}
		if op.Available {
			reason = "available"
		}
		byID[string(op.OperationId)] = reason
	}

	var missing []string
	for _, op := range registry.Operations {
		if !slices.Contains(op.Transports, registry.Bridge) || op.GUIOnly {
			continue
		}
		reason, listed := byID[op.ID]
		if !listed || reason == "notImplemented" {
			missing = append(missing, op.ID+"("+reason+")")
		}
	}
	if len(missing) > 0 {
		t.Fatalf("bridge operations not served in-process: %v", missing)
	}
}
