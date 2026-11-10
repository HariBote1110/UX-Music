package scenarios

import (
	"context"
	"fmt"
	"os"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "99-shutdown", Final: true, Run: runShutdownScenario}) }

// shutdownDrainMillis is the drain deadline the product is given to finish in-flight work.
const shutdownDrainMillis = 2000

// shutdownGrace is how long the product has to exit by itself after shutdownLocalInstance.
const shutdownGrace = 10 * time.Second

// runShutdownScenario is the last call of the run. It asks the product to shut down, then checks
// that the process exits by itself within shutdownGrace and that its IPC socket file is removed.
func runShutdownScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	proc := s.Process()
	if proc == nil {
		return []matrix.Assertion{{Name: "shutdown.process", Pass: false, Message: "no product process is watched"}}
	}
	res := s.Call(ctx, "shutdownLocalInstance", invoke.Input{Body: map[string]any{"drainDeadlineMilliseconds": shutdownDrainMillis}})
	if res.Outcome == invoke.OutcomeUnavailable {
		return shutdownUnavailableAssertions(res.Message)
	}
	if res.Outcome != invoke.OutcomePass {
		return []matrix.Assertion{{Name: "shutdown.call", Pass: false, Message: "shutdownLocalInstance did not pass: " + res.Message}}
	}
	exited := waitForExit(proc, shutdownGrace)
	socketGone := false
	if exited {
		_, err := os.Stat(proc.SocketPath())
		socketGone = os.IsNotExist(err)
	}
	return shutdownAssertions(exited, exited && proc.ExitedCleanly(), socketGone)
}

// waitForExit polls the process until it has exited or the grace period has passed.
func waitForExit(p ProcessState, grace time.Duration) bool {
	deadline := time.Now().Add(grace)
	for !p.Exited() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

// shutdownAssertions turns the three observations into the two recorded assertions.
func shutdownAssertions(exitedWithinGrace, cleanExit, socketRemoved bool) []matrix.Assertion {
	return []matrix.Assertion{
		{
			Name:    "shutdown.exits",
			Pass:    exitedWithinGrace && cleanExit,
			Message: fmt.Sprintf("process exited by itself within %s: %t, with exit status 0: %t", shutdownGrace, exitedWithinGrace, cleanExit),
		},
		{
			Name:    "shutdown.socket-removed",
			Pass:    socketRemoved,
			Message: fmt.Sprintf("IPC socket file removed after shutdown: %t", socketRemoved),
		},
	}
}

// shutdownUnavailableAssertions records that a self-exit cannot be observed. The headless product
// does not wire its platform shutdown hook, so the process exit is left to the runner's SIGTERM.
func shutdownUnavailableAssertions(reason string) []matrix.Assertion {
	msg := "not observed: shutdownLocalInstance answered capability_unavailable (" + reason + "); the runner stops the process with SIGTERM"
	return []matrix.Assertion{
		{Name: "shutdown.exits", Pass: false, Message: msg},
		{Name: "shutdown.socket-removed", Pass: false, Message: msg},
	}
}
