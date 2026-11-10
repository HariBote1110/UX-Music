package main

import (
	"testing"
	"time"
)

func TestIsolationAssertionsPassWhenLoggedAndNoListeners(t *testing.T) {
	as, ok := isolationAssertions("[Serve] network isolated: LAN, mDNS and sync are disabled\n", 0, true)
	if !ok {
		t.Fatalf("expected pass, got %+v", as)
	}
	if len(as) != 2 || as[0].Name != "copy.isolated-log" || as[1].Name != "copy.no-tcp-listeners" {
		t.Errorf("unexpected assertions: %+v", as)
	}
}

func TestIsolationAssertionsFailWithoutLogLine(t *testing.T) {
	if _, ok := isolationAssertions("[Serve] started\n", 0, true); ok {
		t.Errorf("missing isolation line must fail")
	}
}

func TestIsolationAssertionsFailWithListeners(t *testing.T) {
	if _, ok := isolationAssertions("network isolated\n", 1, true); ok {
		t.Errorf("a TCP listener must fail")
	}
}

func TestIsolationAssertionsFailWhenNotObserved(t *testing.T) {
	as, ok := isolationAssertions("network isolated\n", 0, false)
	if ok {
		t.Fatalf("lsof unavailable must count as not observed (fail)")
	}
	if as[1].Pass || as[1].Message == "" {
		t.Errorf("listener assertion should record not observed: %+v", as[1])
	}
}

func TestStartTimeAssertionFailsAbove120Seconds(t *testing.T) {
	if a := startTimeAssertion(46 * time.Second); !a.Pass || a.Name != "copy.start-time" {
		t.Errorf("46 s must pass: %+v", a)
	}
	if a := startTimeAssertion(120 * time.Second); !a.Pass {
		t.Errorf("exactly 120 s must pass: %+v", a)
	}
	if a := startTimeAssertion(121 * time.Second); a.Pass || a.Message == "" {
		t.Errorf("121 s must fail with a message: %+v", a)
	}
}
