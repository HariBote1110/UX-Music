package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ux-music-sidecar/tools/e2everify/copymode"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/parity"
	"ux-music-sidecar/tools/e2everify/runner"
)

// prepareCopy validates the input folder and copies it into a fresh temp folder.
// The input is only read. The caller removes the returned folder unless --keep is set.
func prepareCopy(src string) (string, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	if err := copymode.ValidateInput(abs); err != nil {
		return "", err
	}
	dst, err := os.MkdirTemp("/tmp", "uxv-")
	if err != nil {
		return "", err
	}
	stats, err := copymode.Copy(abs, dst)
	if err != nil {
		_ = os.RemoveAll(dst)
		return "", fmt.Errorf("copy %s: %w", abs, err)
	}
	fmt.Printf("copy: %d files, %.1f MiB, %s -> %s\n", stats.Files, float64(stats.Bytes)/(1<<20), stats.Duration.Round(time.Millisecond), dst)
	return dst, nil
}

// isolationAssertions returns the two isolation assertions for a copy run and whether both
// passed. observed is false when lsof was not available; that counts as a failure.
func isolationAssertions(logText string, listeners int, observed bool) ([]matrix.Assertion, bool) {
	logged := runner.HasIsolationLine(logText)
	logA := matrix.Assertion{Name: "copy.isolated-log", Pass: logged}
	if logged {
		logA.Message = "process log contains the network isolation line"
	} else {
		logA.Message = "process log has no network isolation line"
	}
	listenA := matrix.Assertion{Name: "copy.no-tcp-listeners"}
	switch {
	case !observed:
		listenA.Message = "lsof not available: TCP listeners not observed (counted as a failure)"
	case listeners == 0:
		listenA.Pass = true
		listenA.Message = "the product has no TCP listeners"
	default:
		listenA.Message = fmt.Sprintf("the product has %d TCP listener(s)", listeners)
	}
	as := []matrix.Assertion{logA, listenA}
	return as, logA.Pass && listenA.Pass
}

// maxCopyStart is the start duration above which the copy.start-time assertion fails.
const maxCopyStart = 120 * time.Second

// startTimeAssertion passes when the product answered on IPC within maxCopyStart.
func startTimeAssertion(d time.Duration) matrix.Assertion {
	a := matrix.Assertion{Name: "copy.start-time", Pass: d <= maxCopyStart}
	if a.Pass {
		a.Message = fmt.Sprintf("product answered on IPC after %s (limit %s)", d.Round(time.Millisecond), maxCopyStart)
	} else {
		a.Message = fmt.Sprintf("product took %s to answer on IPC (limit %s): migration or start-up regressed", d.Round(time.Millisecond), maxCopyStart)
	}
	return a
}

// checkIsolation runs the isolation checks against a started copy-mode child.
func checkIsolation(pid int, logPath string) ([]matrix.Assertion, error) {
	raw, err := os.ReadFile(logPath)
	if err != nil {
		return nil, err
	}
	listeners, observed, err := runner.TCPListeners(pid)
	if err != nil {
		return nil, fmt.Errorf("list TCP listeners of pid %d: %w", pid, err)
	}
	as, ok := isolationAssertions(string(raw), listeners, observed)
	if !ok {
		var msgs []string
		for _, a := range as {
			if !a.Pass {
				msgs = append(msgs, a.Name+": "+a.Message)
			}
		}
		return as, fmt.Errorf("isolation not established: %s", strings.Join(msgs, "; "))
	}
	return as, nil
}

// writeParity writes parity.json and appends the Japanese parity section to REPORT.md.
func writeParity(outDir string, rep parity.Report) error {
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "parity.json"), append(raw, '\n'), 0o644); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(outDir, "REPORT.md"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("\n" + parity.Markdown(rep))
	return err
}
