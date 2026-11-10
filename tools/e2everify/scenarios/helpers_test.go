package scenarios

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// fakeClock advances only when Sleep is called, so polling is deterministic.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time        { return c.now }
func (c *fakeClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

func TestPollUntilReturnsWhenCheckSucceeds(t *testing.T) {
	clk := &fakeClock{}
	calls := 0
	err := pollUntil(context.Background(), clk, time.Minute, time.Second, func(context.Context) (bool, error) {
		calls++
		return calls == 3, nil
	})
	if err != nil {
		t.Fatalf("pollUntil: %v", err)
	}
	if calls != 3 {
		t.Fatalf("check called %d times, want 3", calls)
	}
	if got := clk.Now().Sub(time.Time{}); got != 2*time.Second {
		t.Fatalf("slept %v, want 2s between three checks", got)
	}
}

func TestPollUntilTimesOutWithInjectedClock(t *testing.T) {
	clk := &fakeClock{}
	calls := 0
	err := pollUntil(context.Background(), clk, 10*time.Second, 3*time.Second, func(context.Context) (bool, error) {
		calls++
		return false, nil
	})
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if calls < 3 || calls > 5 {
		t.Fatalf("check called %d times, expected about one per 3s over 10s", calls)
	}
	if clk.Now().Sub(time.Time{}) < 10*time.Second {
		t.Fatalf("gave up after %v, before the 10s timeout", clk.Now().Sub(time.Time{}))
	}
}

func TestPollUntilStopsOnCheckError(t *testing.T) {
	clk := &fakeClock{}
	boom := errors.New("boom")
	calls := 0
	err := pollUntil(context.Background(), clk, time.Minute, time.Second, func(context.Context) (bool, error) {
		calls++
		return false, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if calls != 1 {
		t.Fatalf("check called %d times after an error, want 1", calls)
	}
}

func TestPollUntilHonoursCancelledContext(t *testing.T) {
	clk := &fakeClock{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := pollUntil(ctx, clk, time.Minute, time.Second, func(context.Context) (bool, error) {
		return false, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestJobTerminal(t *testing.T) {
	for _, s := range []string{"queued", "waitingForOwner", "running", "cancelling"} {
		if jobTerminal(s) {
			t.Errorf("%s reported terminal", s)
		}
	}
	for _, s := range []string{"succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted"} {
		if !jobTerminal(s) {
			t.Errorf("%s not reported terminal", s)
		}
	}
}

func TestPatchBuilders(t *testing.T) {
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"string set", setString("x"), map[string]any{"kind": "set", "value": "x"}},
		{"bool set", setBool(true), map[string]any{"kind": "set", "value": true}},
		{"number set", setNumber(1.5), map[string]any{"kind": "set", "value": 1.5}},
		{"clear", clearValue(), map[string]any{"kind": "clear"}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %#v, want %#v", c.name, c.got, c.want)
		}
	}
}
