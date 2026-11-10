package server

import (
	"context"
	"time"
)

// shutdownResponseGrace lets the shutdownLocalInstance receipt reach the caller
// before RunHeadlessServe closes the listeners that carried the request.
const shutdownResponseGrace = 250 * time.Millisecond

// headlessShutdownController implements the platform service's
// ShutdownController for the headless host. Drain only requests the orderly
// stop that SIGTERM and POST /v1/local/shutdown already use; RunHeadlessServe
// performs the teardown (LAN server, IPC socket, instance lock) afterwards.
// Draining inline would deadlock, because the teardown waits for this request.
type headlessShutdownController struct{}

func (headlessShutdownController) Drain(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	headlessShutdownTrigger()
	return nil
}
