// Package instancelock coordinates ownership of a user data directory.
package instancelock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// errLockWouldBlock reports that another open file description already owns
// the lock. Each platform backend maps its native would-block error to it.
var errLockWouldBlock = errors.New("instance lock is held by another process")

type Holder struct {
	App       string    `json:"app"`
	Mode      string    `json:"mode"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
}

// ConflictError means another open file description owns the directory lock.
// Holder is nil when the owner's metadata cannot be read or is incomplete.
type ConflictError struct{ Holder *Holder }

func (e *ConflictError) Error() string {
	if e.Holder == nil {
		return "user data directory is already in use (holder unavailable)"
	}
	return fmt.Sprintf("user data directory is already in use by %s (%s, pid %d)", e.Holder.App, e.Holder.Mode, e.Holder.PID)
}

// Acquire takes a non-blocking exclusive lock. The file is never removed:
// unlinking it could let processes lock different inodes for the same directory.
// PID and StartedAt always describe this process's acquisition.
func Acquire(userDataPath string, holder Holder) (release func(), err error) {
	if err := os.MkdirAll(userDataPath, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(userDataPath, ".instance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(file); err != nil {
		defer file.Close()
		if !errors.Is(err, errLockWouldBlock) {
			return nil, err
		}
		conflict := &ConflictError{}
		var current Holder
		if json.NewDecoder(io.LimitReader(file, 16384)).Decode(&current) == nil && current.App != "" && current.Mode != "" && current.PID > 0 && !current.StartedAt.IsZero() {
			conflict.Holder = &current
		}
		return nil, conflict
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = file.Close() }) }
	holder.PID = os.Getpid()
	holder.StartedAt = time.Now().UTC()
	if err := file.Truncate(0); err != nil {
		release()
		return nil, err
	}
	if err := json.NewEncoder(file).Encode(holder); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
