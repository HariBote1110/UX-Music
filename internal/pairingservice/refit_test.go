package pairingservice

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

func TestPairingHostWideLimit(t *testing.T) {
	f := newFixture(t)
	for source := 1; source <= 6; source++ {
		address := WithSourceAddress(ctx, netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", source)))
		for attempt := 0; attempt < 10; attempt++ {
			if e := f.s.limit(address); e != nil {
				t.Fatalf("source %d attempt %d: %v", source, attempt, e)
			}
		}
	}
	address := WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.7"))
	code(t, f.s.limit(address), "rate_limited")
	f.now.Add(int64(time.Minute))
	if e := f.s.limit(address); e != nil {
		t.Fatal(e)
	}
}
