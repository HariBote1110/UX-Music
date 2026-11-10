package runner

import "testing"

func TestParseLsofListeners(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want int
	}{
		{"header only", "COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME\n", 0},
		{"empty", "", 0},
		{"two listeners", "COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME\nux-music 1 me 9u IPv4 0x1 0t0 TCP 127.0.0.1:8080 (LISTEN)\nux-music 1 me 10u IPv6 0x2 0t0 TCP *:9000 (LISTEN)\n", 2},
	}
	for _, c := range cases {
		if got := parseLsofListeners(c.out); got != c.want {
			t.Errorf("%s: parseLsofListeners = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestIsolationLogLine(t *testing.T) {
	if !HasIsolationLine("[Serve] network isolated: LAN, mDNS and sync are disabled\n") {
		t.Errorf("isolation line not recognised")
	}
	if HasIsolationLine("[Serve] listening\n") {
		t.Errorf("unrelated line recognised as isolation")
	}
}
