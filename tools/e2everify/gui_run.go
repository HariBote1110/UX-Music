package main

// GUI mode: launches the real Debug Mac app in the background on a synthetic
// fixture (never the user's library), drives it with the app's in-process input
// script, and checks the results from outside through the contract on the IPC socket.
// The harness never runs xcodebuild; scripts/verify-native-mac.sh builds the app.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/gui"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/runner"
)

const (
	guiBinaryRel   = "Contents/MacOS/UX Music Native"
	guiTrackCount  = 6 // fixture.Generate writes six tracks
	guiStopGrace   = 10 * time.Second
	guiPIDWait     = 20 * time.Second
	guiScriptSleep = 40.0 // seconds the input script keeps the app alive
)

// runGUI runs the G1 launch scenario and writes results.json and REPORT.md into outDir.
func runGUI(ctx context.Context, outDir, appPath string, startTimeout time.Duration) int {
	appBin := filepath.Join(appPath, guiBinaryRel)
	if _, err := os.Stat(appBin); err != nil {
		return harness("find app binary (build it with scripts/verify-native-mac.sh)", err)
	}
	tmp, err := os.MkdirTemp("/tmp", "uxg-")
	if err != nil {
		return harness("create temp folder", err)
	}
	defer os.RemoveAll(tmp)
	dataDir := filepath.Join(tmp, "fixture-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return harness("create fixture folder", err)
	}
	if _, err := fixture.Generate(dataDir); err != nil {
		return harness("generate fixture", err)
	}
	if err := setLegacyVolumeZero(dataDir); err != nil {
		return harness("set legacy volume to 0", err)
	}
	// The override must be exactly the fixture folder; refuse otherwise (exit 2).
	if err := gui.CheckLaunch(dataDir, dataDir); err != nil {
		return harness("refuse to launch", err)
	}

	scriptPath := filepath.Join(tmp, "input-script.txt")
	var script gui.ScriptBuilder
	script.Log("started").Sleep(guiScriptSleep)
	if err := script.Err(); err != nil {
		return harness("build input script", err)
	}
	if err := os.WriteFile(scriptPath, []byte(script.String()), 0o600); err != nil {
		return harness("write input script", err)
	}

	appStdout := filepath.Join(outDir, "app.log")
	appStderr := filepath.Join(outDir, "app.stderr.log")
	started := time.Now()
	openArgs := []string{"-g", "-n", appPath,
		"--env", "UXM_USER_DATA_PATH=" + dataDir,
		"--env", runner.IsolatedEnv,
		"--stdout", appStdout, "--stderr", appStderr,
		"--args", "--debug-input-script", scriptPath}
	if out, err := exec.Command("open", openArgs...).CombinedOutput(); err != nil {
		return harness("launch app with open", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out))))
	}
	pid, err := findAppPID(appBin, scriptPath, guiPIDWait)
	if err != nil {
		return harness("find launched app pid", err)
	}
	// Terminate ONLY this pid, on every return path.
	stopped, killed := false, false
	stop := func() {
		if !stopped {
			stopped = true
			killed = stopProcess(pid, guiStopGrace)
		}
	}
	defer stop()

	if err := runner.WaitSocket(ctx, dataDir, startTimeout, func() bool { return !processAlive(pid) }); err != nil {
		return harness("IPC socket did not answer", err)
	}
	startDur := time.Since(started)

	inv, err := invoke.New(runner.SocketPath(dataDir))
	if err != nil {
		return harness("create invoker", err)
	}
	var assertions []matrix.Assertion
	assertions = append(assertions, matrix.Assertion{Name: "gui.launch.socket", Pass: true,
		Message: fmt.Sprintf("IPC socket answered after %s", startDur.Round(time.Millisecond))})

	detail := &matrix.GUIDetail{CapabilitiesAvailable: []string{}, CapabilitiesUnavailable: []matrix.UnavailableOperation{}}
	caps := inv.Invoke(ctx, "getCapabilities", invoke.Input{})
	assertions = append(assertions, capabilitiesAssertion(caps, detail))

	tracks := inv.Invoke(ctx, "listTracks", invoke.Input{Query: url.Values{"limit": {"200"}}})
	assertions = append(assertions, tracksAssertion(tracks))

	settings := inv.Invoke(ctx, "getSettings", invoke.Input{})
	assertions = append(assertions, volumeZeroAssertion(settings))

	listeners, observed, lerr := runner.TCPListeners(pid)
	if lerr != nil {
		observed = false
	}
	appLogText := readFileOrEmpty(appStdout)
	isoAssertions, _ := isolationAssertions(appLogText, listeners, observed)
	for i := range isoAssertions {
		isoAssertions[i].Name = "gui." + strings.TrimPrefix(isoAssertions[i].Name, "copy.")
	}
	assertions = append(assertions, isoAssertions...)

	stop()
	socketGone := false
	if _, err := os.Stat(runner.SocketPath(dataDir)); errors.Is(err, os.ErrNotExist) {
		socketGone = true
	}

	exitDesc := fmt.Sprintf("stopped pid %d with SIGTERM", pid)
	if killed {
		exitDesc = fmt.Sprintf("pid %d ignored SIGTERM and was stopped with SIGKILL", pid)
	}
	report := matrix.Report{
		Assertions: assertions,
		Summary:    matrix.Summarise(nil),
		GUI:        detail,
		Run: matrix.RunInfo{
			Mode: matrix.ModeGUI, Binary: appBin, DataDir: "removed after run",
			StartedAt: started, FinishedAt: time.Now(), ProcessExit: exitDesc,
			SocketRemoved: socketGone, StartMs: startDur.Milliseconds(),
		},
	}
	if err := writeOutputs(outDir, report); err != nil {
		return harness("write outputs", err)
	}
	if err := appendGUISection(outDir, detail); err != nil {
		return harness("write GUI section", err)
	}
	printSummary(os.Stdout, report, outDir)
	return matrix.ExitCodeFor(matrix.ModeGUI, nil, assertions)
}

// setLegacyVolumeZero sets the legacy settings `volume` key to 0 so the migrated
// defaultVolume is 0 and nothing audible plays.
func setLegacyVolumeZero(dataDir string) error {
	path := filepath.Join(dataDir, "settings.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	doc["volume"] = 0
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

// findAppPID returns the pid whose command line names both the app binary and the
// input script path. The `open` process is excluded because it lacks the binary path.
func findAppPID(appBin, scriptPath string, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		out, err := exec.Command("ps", "-axww", "-o", "pid=,command=").Output()
		if err != nil {
			return 0, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			parts := strings.SplitN(line, " ", 2)
			if len(parts) != 2 {
				continue
			}
			if strings.Contains(parts[1], appBin) && strings.Contains(parts[1], scriptPath) {
				pid, err := strconv.Atoi(parts[0])
				if err == nil {
					return pid, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("no process runs %s with script %s within %s", appBin, scriptPath, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// stopProcess sends SIGTERM to exactly this pid, then SIGKILL after the grace period.
// It reports whether SIGKILL was needed.
func stopProcess(pid int, grace time.Duration) (killed bool) {
	if !processAlive(pid) {
		return false
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if processAlive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		return true
	}
	return false
}

func readFileOrEmpty(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

// resultObject returns the `result` object of a contract response envelope.
func resultObject(decoded any) map[string]any {
	m, _ := decoded.(map[string]any)
	r, _ := m["result"].(map[string]any)
	return r
}

// capabilitiesAssertion records the available and unavailable operations of getCapabilities.
func capabilitiesAssertion(res invoke.Result, detail *matrix.GUIDetail) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.capabilities"}
	if res.Outcome != invoke.OutcomePass {
		a.Message = "getCapabilities did not pass: " + res.Message
		return a
	}
	ops, _ := resultObject(res.Decoded)["operations"].([]any)
	for _, raw := range ops {
		obj, _ := raw.(map[string]any)
		id, _ := obj["operationId"].(string)
		if avail, _ := obj["available"].(bool); avail {
			detail.CapabilitiesAvailable = append(detail.CapabilitiesAvailable, id)
			continue
		}
		reason := ""
		if r, ok := obj["unavailableReason"].(map[string]any); ok {
			reason, _ = r["code"].(string)
		}
		detail.CapabilitiesUnavailable = append(detail.CapabilitiesUnavailable, matrix.UnavailableOperation{OperationID: id, Reason: reason})
	}
	a.Pass = len(ops) > 0
	a.Message = fmt.Sprintf("getCapabilities reports %d operations: %d available, %d unavailable",
		len(ops), len(detail.CapabilitiesAvailable), len(detail.CapabilitiesUnavailable))
	return a
}

// tracksAssertion passes when listTracks returns the fixture's track count.
func tracksAssertion(res invoke.Result) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.launch.tracks"}
	if res.Outcome != invoke.OutcomePass {
		a.Message = "listTracks did not pass: " + res.Message
		return a
	}
	items, _ := resultObject(res.Decoded)["items"].([]any)
	a.Pass = len(items) == guiTrackCount
	a.Message = fmt.Sprintf("listTracks returns %d tracks (want %d)", len(items), guiTrackCount)
	return a
}

// volumeZeroAssertion passes when the migrated playback.defaultVolume is exactly 0.
func volumeZeroAssertion(res invoke.Result) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.volume-zero"}
	if res.Outcome != invoke.OutcomePass {
		a.Message = "getSettings did not pass: " + res.Message
		return a
	}
	playback, _ := resultObject(res.Decoded)["playback"].(map[string]any)
	v, ok := playback["defaultVolume"].(float64)
	a.Pass = ok && v == 0
	a.Message = fmt.Sprintf("playback.defaultVolume = %v (want 0 before any playback)", playback["defaultVolume"])
	return a
}

// appendGUISection adds the capability lists to REPORT.md.
func appendGUISection(outDir string, d *matrix.GUIDetail) error {
	f, err := os.OpenFile(filepath.Join(outDir, "REPORT.md"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	var b strings.Builder
	b.WriteString("\n## GUI 検証: getCapabilities\n\n")
	fmt.Fprintf(&b, "利用可能（%d）: %s\n\n", len(d.CapabilitiesAvailable), strings.Join(d.CapabilitiesAvailable, ", "))
	fmt.Fprintf(&b, "利用不可（%d）:\n\n", len(d.CapabilitiesUnavailable))
	for _, u := range d.CapabilitiesUnavailable {
		fmt.Fprintf(&b, "- %s: %s\n", u.OperationID, u.Reason)
	}
	_, err = f.WriteString(b.String())
	return err
}
