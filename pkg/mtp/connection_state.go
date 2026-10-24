package mtp

import (
	"sync"
	"sync/atomic"
)

// ConnectionState coordinates bridge transfers, ejection and monitor attempts.
// Callers must hold Mu when accessing the suppression flag. The atomic counter
// allows ejection to refuse immediately even while the monitor holds Mu. It is
// separate from the device mutex so an active transfer can refuse ejection
// immediately, without waiting for USB I/O to finish.
type ConnectionState struct {
	Mu                  sync.Mutex
	ActiveTransfers     atomic.Int64
	ReconnectSuppressed bool
}
