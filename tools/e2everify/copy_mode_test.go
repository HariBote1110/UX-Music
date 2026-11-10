package main

import "testing"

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
