package scenarios

import "fmt"

// firstBytesRange returns the Range header that asks for the first n bytes (inclusive end).
func firstBytesRange(n int) string { return fmt.Sprintf("bytes=0-%d", n-1) }
