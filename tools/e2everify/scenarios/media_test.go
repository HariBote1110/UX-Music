package scenarios

import "testing"

func TestSHA256HexMatchesKnownDigest(t *testing.T) {
	// SHA-256 of "abc", as FIPS 180-2 defines it.
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := sha256Hex([]byte("abc")); got != want {
		t.Fatalf("sha256Hex = %s, want %s", got, want)
	}
}

func TestFirstBytesRangeHeaderIsInclusive(t *testing.T) {
	if got := firstBytesRange(1024); got != "bytes=0-1023" {
		t.Fatalf("firstBytesRange(1024) = %q, want bytes=0-1023", got)
	}
}
