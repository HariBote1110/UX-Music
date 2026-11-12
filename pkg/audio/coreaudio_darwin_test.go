//go:build darwin

package audio

import (
	"sort"
	"testing"
)

// Smoke test: the CoreAudio enumeration must not panic and must return names
// in sorted order. An empty result is acceptable on hosts without audio hardware.
// Names are deliberately not logged.
func TestSystemOutputDeviceNamesSmoke(t *testing.T) {
	names := SystemOutputDeviceNames()
	if !sort.StringsAreSorted(names) {
		t.Fatal("CoreAudio output device names are not sorted")
	}
}
