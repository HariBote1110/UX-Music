package runner

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
)

// isolationLine is what the product prints in --serve mode when UXM_NETWORK_ISOLATED=1.
const isolationLine = "network isolated"

// IsolatedEnv is the environment entry that switches the product to network isolation.
const IsolatedEnv = "UXM_NETWORK_ISOLATED=1"

// HasIsolationLine reports whether a process log contains the isolation line.
func HasIsolationLine(log string) bool {
	return strings.Contains(log, isolationLine)
}

// parseLsofListeners counts the data lines of `lsof -nP -a -p <pid> -iTCP -sTCP:LISTEN`.
// The first line is the header; lsof prints nothing else when there is no match.
func parseLsofListeners(out string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "COMMAND") {
			continue
		}
		n++
	}
	return n
}

// TCPListeners returns the number of TCP sockets the process is listening on.
// observed is false when lsof is not available, so the check could not be made.
func TCPListeners(pid int) (count int, observed bool, err error) {
	path, lookErr := exec.LookPath("lsof")
	if lookErr != nil || path == "" {
		return 0, false, nil
	}
	out, runErr := exec.Command(path, "-nP", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN").Output()
	var exitErr *exec.ExitError
	if runErr != nil && !(errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1) {
		return 0, false, runErr
	}
	return parseLsofListeners(string(out)), true, nil
}
