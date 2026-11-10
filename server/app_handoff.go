package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
)

// handoffSocketPathFunc returns the same-machine IPC socket of the resident
// instance. It is a function seam so tests can point it at a temporary data
// folder.
var handoffSocketPathFunc = defaultHandoffSocketPath

const (
	handoffHTTPTimeout      = 1500 * time.Millisecond
	handoffPortPollTimeout  = 10 * time.Second
	handoffPortPollInterval = 100 * time.Millisecond
	// handoffDrainDeadlineMilliseconds bounds the resident instance's drain
	// when the fallback shutdown is used. It matches handoffPortPollTimeout.
	handoffDrainDeadlineMilliseconds = 10000
)

// identityProbeResult is the outcome of probing the resident instance's identity.
type identityProbeResult struct {
	reachable bool
	roles     []string
}

// probeIdentity asks the IPC socket at socketPath for its identity. The LAN
// listener is TLS-only and may be disabled, so the same-UID IPC transport is the
// only same-machine path. Any failure (no socket, refused, timeout, malformed
// reply) means "not reachable": from the caller's point of view there is nobody
// to hand off to or from.
func probeIdentity(socketPath string) identityProbeResult {
	client := newCLIIPCClient(socketPath)
	defer client.transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), handoffHTTPTimeout)
	defer cancel()
	raw, err := client.invokeCLI(ctx, "getIdentity", "handoff-identity", json.RawMessage("{}"))
	if err != nil {
		return identityProbeResult{}
	}
	var identity struct {
		Roles []string `json:"roles"`
	}
	if err := json.Unmarshal(raw, &identity); err != nil {
		return identityProbeResult{}
	}
	return identityProbeResult{reachable: true, roles: identity.Roles}
}

func rolesContain(roles []string, target string) bool {
	for _, r := range roles {
		if r == target {
			return true
		}
	}
	return false
}

func defaultHandoffSocketPath() string {
	return filepath.Join(config.GetUserDataPath(), "ipc", "api.sock")
}

// performGUIHandoff is called from Startup, before StartLANServer binds. It
// probes the IPC socket to see whether a resident instance holds this data
// folder:
//   - Nobody reachable: nothing to do, GUI proceeds to bind normally.
//   - A resident headless (`--serve`) instance: take over — bootout via
//     launchctl (through currentLaunchAgentRunner), falling back to
//     shutdownLocalInstance over IPC if the bootout call itself fails (e.g.
//     the agent was never installed via --install-agent), then poll until the
//     socket stops answering. Returns true so Startup can remember to
//     bootstrap the agent again on Shutdown.
//   - Another GUI instance: do NOT take over (there is nothing to hand off
//     — a second GUI has no business evicting the first one). Log a
//     warning and return false; the caller then runs without the handoff.
func performGUIHandoff() bool {
	return performGUIHandoffWithResident(false)
}

func performGUIHandoffWithResident(knownHeadless bool) bool {
	socketPath := handoffSocketPathFunc()
	resident := probeIdentity(socketPath)
	if !resident.reachable {
		return false
	}
	if rolesContain(resident.roles, ModeGUI) {
		fmt.Println("[Handoff] another GUI instance already answers on the IPC socket; not attempting takeover")
		return false
	}
	// Contract identity advertises "host", not the process mode. Only an
	// existing headless instance lock authorises taking over that host.
	isHeadless := rolesContain(resident.roles, ModeHeadless) ||
		(knownHeadless && rolesContain(resident.roles, "host"))
	if !isHeadless {
		return false
	}

	fmt.Printf("[Handoff] resident headless instance detected on the IPC socket; taking over\n")
	uid := strconv.Itoa(os.Getuid())
	if err := currentLaunchAgentRunner.Bootout(uid, launchAgentLabel); err != nil {
		fmt.Printf("[Handoff] launchctl bootout failed (%v); falling back to shutdownLocalInstance over IPC\n", err)
		requestLocalShutdown(socketPath)
	}
	waitForResidentExit(socketPath)
	return true
}

// requestLocalShutdown asks the resident instance to shut down through the
// shutdownLocalInstance operation on its IPC socket. Used only when launchctl
// bootout fails, e.g. because the resident instance was started manually
// rather than via --install-agent.
func requestLocalShutdown(socketPath string) {
	client := newCLIIPCClient(socketPath)
	defer client.transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), handoffHTTPTimeout)
	defer cancel()
	input := fmt.Sprintf(`{"body":{"drainDeadlineMilliseconds":%d}}`, handoffDrainDeadlineMilliseconds)
	_, _ = client.invokeCLI(ctx, "shutdownLocalInstance", "handoff-shutdown", json.RawMessage(input))
}

// waitForResidentExit polls the IPC socket until the resident instance stops
// answering or handoffPortPollTimeout elapses, whichever comes first. Either
// outcome lets Startup proceed: if the timeout is hit, the lock retry in
// acquireGUIInstanceLock reports the conflict.
func waitForResidentExit(socketPath string) {
	deadline := time.Now().Add(handoffPortPollTimeout)
	for time.Now().Before(deadline) {
		if !probeIdentity(socketPath).reachable {
			return
		}
		time.Sleep(handoffPortPollInterval)
	}
}

// AcquireGUIInstanceLock takes ownership before GUI startup, handing off only
// when the lock metadata identifies a resident server.
func AcquireGUIInstanceLock(userDataPath, app string) (func(), bool, error) {
	return acquireGUIInstanceLock(userDataPath, app, handoffPortPollTimeout)
}

func acquireGUIInstanceLock(userDataPath, app string, timeout time.Duration) (func(), bool, error) {
	holder := instancelock.Holder{App: app, Mode: "gui"}
	release, err := instancelock.Acquire(userDataPath, holder)
	var conflict *instancelock.ConflictError
	if !errors.As(err, &conflict) || conflict.Holder == nil ||
		(conflict.Holder.Mode != "serve" && conflict.Holder.Mode != "headless") {
		return release, false, err
	}

	bootedOut := performGUIHandoffWithResident(true)
	// Port shutdown can precede process exit and flock release. Retry even when
	// no resident answered the probe, as it may already be shutting down.
	deadline := time.Now().Add(timeout)
	for {
		release, err = instancelock.Acquire(userDataPath, holder)
		if !errors.As(err, &conflict) {
			return release, bootedOut, err
		}
		// A competing GUI may have won the race. Never evict it or wait for it.
		if conflict.Holder != nil && conflict.Holder.Mode == "gui" {
			return nil, bootedOut, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, bootedOut, err
		}
		time.Sleep(min(handoffPortPollInterval, remaining))
	}
}

// performGUIHandoff preserves any takeover already performed before startup.
func (a *App) performGUIHandoff() {
	a.bootedOutResidentAgent = performGUIHandoff() || a.bootedOutResidentAgent
}
