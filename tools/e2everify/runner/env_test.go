package runner

import (
	"slices"
	"testing"
)

// A synthetic run starts the product loopback-only: the LAN listener binds 127.0.0.1 and no mDNS is advertised.
func TestSyntheticChildIsLoopbackOnly(t *testing.T) {
	env := childEnv(Config{DataDir: "/tmp/x", Isolated: false})
	if !slices.Contains(env, LoopbackOnlyEnv) {
		t.Fatalf("synthetic child env lacks %s", LoopbackOnlyEnv)
	}
	if slices.Contains(env, IsolatedEnv) {
		t.Fatalf("synthetic child env must not set %s", IsolatedEnv)
	}
}

// A copy-mode run stays fully isolated: no LAN listener at all.
func TestCopyChildIsIsolatedNotLoopback(t *testing.T) {
	env := childEnv(Config{DataDir: "/tmp/x", Isolated: true})
	if !slices.Contains(env, IsolatedEnv) {
		t.Fatalf("copy child env lacks %s", IsolatedEnv)
	}
	if slices.Contains(env, LoopbackOnlyEnv) {
		t.Fatalf("copy child env must not set %s", LoopbackOnlyEnv)
	}
}
