package scenarios

import (
	"context"
	"fmt"
	"time"

	"ux-music-sidecar/tools/e2everify/invoke"
)

const (
	jobTimeout  = 90 * time.Second
	jobInterval = 200 * time.Millisecond
)

// clock is the time source used by polling. Tests inject a fake one.
type clock interface {
	Now() time.Time
	Sleep(d time.Duration)
}

type realClock struct{}

func (realClock) Now() time.Time        { return time.Now() }
func (realClock) Sleep(d time.Duration) { time.Sleep(d) }

// pollUntil calls check every interval until it reports done, returns its error,
// gives up after timeout measured on clk, or stops when ctx is cancelled.
func pollUntil(ctx context.Context, clk clock, timeout, interval time.Duration, check func(context.Context) (bool, error)) error {
	deadline := clk.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		done, err := check(ctx)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if !clk.Now().Before(deadline) {
			return fmt.Errorf("timed out after %v", timeout)
		}
		clk.Sleep(interval)
	}
}

// jobTerminal reports whether a Job status is final. The contract lists these as terminal.
func jobTerminal(status string) bool {
	switch status {
	case "succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}

// setString builds a StringPatch "set" action.
func setString(v string) map[string]any { return map[string]any{"kind": "set", "value": v} }

// setBool builds a BooleanPatch "set" action.
func setBool(v bool) map[string]any { return map[string]any{"kind": "set", "value": v} }

// setNumber builds a NumberPatch "set" action.
func setNumber(v float64) map[string]any { return map[string]any{"kind": "set", "value": v} }

// clearValue builds a ClearValue action, shared by every Set/Clear patch.
func clearValue() map[string]any { return map[string]any{"kind": "clear"} }

// resultOf returns result of a successful envelope, or nil when the call did not pass.
func resultOf(res invoke.Result) map[string]any {
	if res.Outcome != invoke.OutcomePass {
		return nil
	}
	env, ok := res.Decoded.(map[string]any)
	if !ok {
		return nil
	}
	r, _ := env["result"].(map[string]any)
	return r
}

// str reads a string field, or "" when absent.
func str(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

// awaitJob polls getJob until the job is terminal and returns its final result object.
// Every poll is recorded as a getJob call.
func awaitJob(ctx context.Context, s *Session, jobID string) (map[string]any, error) {
	var last map[string]any
	err := pollUntil(ctx, realClock{}, jobTimeout, jobInterval, func(ctx context.Context) (bool, error) {
		res := s.Call(ctx, "getJob", invoke.Input{PathParams: map[string]string{"id": jobID}})
		job := resultOf(res)
		if job == nil {
			return false, fmt.Errorf("getJob %s: %s", jobID, res.Message)
		}
		last = job
		return jobTerminal(str(job, "status")), nil
	})
	if err != nil {
		return last, fmt.Errorf("job %s: %w", jobID, err)
	}
	return last, nil
}
