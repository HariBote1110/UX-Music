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
	guiBinaryRel  = "Contents/MacOS/UX Music Native"
	guiTrackCount = 6 // fixture.Generate writes six tracks
	guiStopGrace  = 10 * time.Second
	guiPIDWait    = 20 * time.Second
	guiDumpDelay  = 4.0 // seconds before the script dumps the library (the model starts after several awaits)
	guiQuitDelay  = 6.0 // seconds between the dump marker and the quit
	guiMarkerWait = 40 * time.Second
	guiQuitLimit  = 10 * time.Second
	guiPlayTitle  = "Alpha One" // fixture track playback starts from (play-title matches a title substring)
)

// runGUI runs the G1 launch scenario and writes results.json and REPORT.md into outDir.
func runGUI(ctx context.Context, root, outDir, appPath string, startTimeout time.Duration, keep bool) int {
	appBin := filepath.Join(appPath, guiBinaryRel)
	if _, err := os.Stat(appBin); err != nil {
		return harness("find app binary (build it with scripts/verify-native-mac.sh)", err)
	}
	tmp, err := os.MkdirTemp("/tmp", "uxg-")
	if err != nil {
		return harness("create temp folder", err)
	}
	if !keep {
		defer os.RemoveAll(tmp)
	} else {
		fmt.Fprintf(os.Stderr, "fixture kept at %s\n", tmp)
	}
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

	// G4: one extra WAV in a folder of its own, dropped on the app after the play phase.
	dropDir := filepath.Join(tmp, "drop")
	if err := os.MkdirAll(dropDir, 0o755); err != nil {
		return harness("create drop folder", err)
	}
	dropPath := filepath.Join(dropDir, "dropped-tone.wav")
	if err := fixture.WriteTone(dropPath, guiDropTone); err != nil {
		return harness("write the dropped tone", err)
	}
	droppedRaw, err := os.ReadFile(dropPath)
	if err != nil {
		return harness("read the dropped tone", err)
	}
	dropDigest := sha256Hex(droppedRaw)

	scriptPath := filepath.Join(tmp, "input-script.txt")
	var script gui.ScriptBuilder
	script.Log("started").Sleep(guiDumpDelay).Dump("library").Log("dumped").Sleep(1).
		Call("play-title", guiPlayTitle).Log("play-requested").Sleep(guiPlayWindow).
		Call("toggle-play").Log("paused").Sleep(1).
		Log("drop-requested").Drop(dropPath).Log("dropped").Sleep(guiDropHold).
		Dump("after-drop").Log("drop-done").Sleep(1).
		Contract("getCache", "{}").Contract("createPairingInvitation", `{"body":{"mode":"qr"}}`).Sleep(1).
		Log("quitting").Quit()
	if err := script.Err(); err != nil {
		return harness("build input script", err)
	}
	if err := os.WriteFile(scriptPath, []byte(script.String()), 0o600); err != nil {
		return harness("write input script", err)
	}

	appStdout := filepath.Join(outDir, "app.log")
	appStderr := filepath.Join(outDir, "app.stderr.log")
	// Logs of earlier runs must not be mistaken for this run's markers.
	for _, stale := range []string{appStdout, appStderr} {
		if err := os.Remove(stale); err != nil && !errors.Is(err, os.ErrNotExist) {
			return harness("remove stale app log", err)
		}
	}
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
	baseline, _ := itemIDsOf(tracks)

	settings := inv.Invoke(ctx, "getSettings", invoke.Input{})
	volume := volumeZeroAssertion(settings)
	assertions = append(assertions, volume)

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

	socketGone := false
	if volume.Pass {
		// G2: the app's own dump (read in-process by the app) against the contract.
		dumpLines, dumped := waitForMarker(appStderr, "dumped", guiMarkerWait)
		playlists := inv.Invoke(ctx, "listPlaylists", invoke.Input{Query: url.Values{"limit": {"200"}}})
		assertions = append(assertions, libraryVisibleAssertion(dumpLines, dumped, tracks, playlists))

		// G3: Space starts playback in the app; the harness reads the session over IPC while it plays.
		if _, ok := waitForMarker(appStderr, "play-requested", guiMarkerWait); ok {
			samples := sampleWhilePlaying(ctx, inv)
			var queue []string
			trackOf := map[string]string{}
			if sess, ok := firstSession(ctx, inv); ok {
				id, _ := sess["sessionId"].(string)
				queue, trackOf = queueOrder(ctx, inv, id)
			}
			assertions = append(assertions, playingAssertion(samples), positionAssertion(samples), queueOrderAssertion(samples, queue))
			// G5: the output checks run while the play phase's session exists.
			assertions = append(assertions, outputsAssertions(ctx, inv)...)
			assertions = append(assertions, pausedAssertion(ctx, inv), playCountAssertion(ctx, inv, trackOf, queue))
			if err := writePlayCountDiagnostics(outDir, appStdout, appStderr); err != nil {
				return harness("write play-count diagnostics", err)
			}
		} else {
			for _, name := range []string{"gui.play.playing", "gui.play.position-advances", "gui.play.queue-order", "gui.play.paused", "gui.play.play-count"} {
				assertions = append(assertions, matrix.Assertion{Name: name, Message: "no [input] play-requested marker: the script did not reach the Space key"})
			}
			assertions = append(assertions, notRunAssertions(outputNames, "no [input] play-requested marker: the script did not reach the Space key")...)
		}

		// G4: the script drops the extra WAV; the harness polls the contract while the script holds the app.
		if _, dropped := waitForMarker(appStderr, "dropped", guiMarkerWait); dropped {
			assertions = append(assertions, dropImportAssertions(ctx, inv, runner.SocketPath(dataDir), tmp, dropPath, dropDigest, baseline)...)
			if lines, done := waitForMarker(appStderr, "drop-done", guiMarkerWait); done {
				assertions = append(assertions, dropDumpAssertion(lines))
			} else {
				assertions = append(assertions, matrix.Assertion{Name: "gui.drop-import.dump", Message: "no [input] drop-done marker: the script did not reach the dump after the drop"})
			}
		} else {
			assertions = append(assertions, notRunAssertions(dropNames, "no [input] dropped marker: the script did not reach the drop")...)
		}

		// G7: the Sync screens' calls (the storage tab's getCache and the invitation QR's createPairingInvitation)
		// through the app's in-process bridge, the path the route table serves. The script sends them before quit.
		contractLines, _ := waitForMarker(appStderr, "quitting", guiMarkerWait)
		assertions = append(assertions, contractAssertions(contractLines)...)

		// G6: the script's quit line ends the app; time the exit from the quitting marker.
		if _, quitting := waitForMarker(appStderr, "quitting", guiMarkerWait); quitting {
			exitedIn, gone := waitGone(pid, guiQuitLimit)
			assertions = append(assertions, quitExitAssertion(exitedIn, gone))
		} else {
			assertions = append(assertions, matrix.Assertion{Name: "gui.quit.exit", Message: "no [input] quitting marker: the script did not reach quit"})
		}
	} else {
		// The volume guard failed: the app is stopped before the script can press Space.
		for _, name := range append([]string{"gui.library-visible", "gui.play.playing", "gui.play.position-advances", "gui.play.queue-order", "gui.play.paused", "gui.play.play-count", "gui.quit.exit"}, contractNames...) {
			assertions = append(assertions, matrix.Assertion{Name: name, Message: "not run: gui.volume-zero failed, so the app was stopped before any playback"})
		}
		assertions = append(assertions, notRunAssertions(append(append([]string{}, outputNames...), dropNames...), "not run: gui.volume-zero failed, so the app was stopped before any playback")...)
	}
	aliveBeforeStop := processAlive(pid)
	stop() // terminates the pid only if it is still alive
	if _, err := os.Stat(runner.SocketPath(dataDir)); errors.Is(err, os.ErrNotExist) {
		socketGone = true
	}
	assertions = append(assertions, matrix.Assertion{Name: "gui.quit.socket-removed", Pass: socketGone,
		Message: map[bool]string{true: "IPC socket file removed after exit", false: "IPC socket file still present after exit"}[socketGone]})
	assertions = append(assertions, lockReleasedAssertion(dataDir))

	exitDesc := fmt.Sprintf("pid %d exited by itself (script quit)", pid)
	if aliveBeforeStop {
		exitDesc = fmt.Sprintf("pid %d was still running after the script; stopped with SIGTERM", pid)
	}
	if killed {
		exitDesc = fmt.Sprintf("pid %d ignored SIGTERM and was stopped with SIGKILL", pid)
	}
	report := matrix.Report{
		Assertions: assertions,
		Summary:    matrix.Summarise(nil),
		GUI:        detail,
		Run: matrix.RunInfo{
			Mode: matrix.ModeGUI, Binary: matrix.DisplayPath(root, appBin), DataDir: "removed after run",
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
	printSummary(os.Stdout, report, root, outDir)
	return matrix.ExitCodeFor(matrix.ModeGUI, nil, assertions)
}

// contractOperations are the in-process calls the input script makes (G7): the Sync storage tab and the invitation QR.
var contractOperations = []string{"getCache", "createPairingInvitation"}

// contractNames are the G7 assertions, for runs that stop before them.
var contractNames = []string{"gui.contract.getCache", "gui.contract.createPairingInvitation"}

// contractAssertions reads each contract reply the script logged. A pass needs the in-process bridge to answer 200;
// an unsupported operation shows up as a failed reply carrying the app's error text.
func contractAssertions(lines []gui.InputLine) []matrix.Assertion {
	var out []matrix.Assertion
	for _, op := range contractOperations {
		a := matrix.Assertion{Name: "gui.contract." + op, Message: "no [input] contract line for " + op + ": the script did not reach it"}
		for _, l := range lines {
			if l.Label != "contract" {
				continue
			}
			name, status, ok := gui.ParseContractReply(l.Body)
			if !ok || name != op {
				continue
			}
			a.Pass = status == 200
			a.Message = "in-process bridge: " + strings.TrimSpace(l.Body)
			break
		}
		out = append(out, a)
	}
	return out
}

// outputNames and dropNames are the G4 and G5 assertions, for runs that stop before them.
var (
	outputNames = []string{"gui.outputs.list", "gui.outputs.current", "gui.outputs.set-same", "gui.outputs.readback"}
	dropNames   = []string{"gui.drop-import.tracks", "gui.drop-import.new-track", "gui.drop-import.bytes", "gui.drop-import.dump"}
)

// notRunAssertions reports each named assertion as not run with the same reason.
func notRunAssertions(names []string, reason string) []matrix.Assertion {
	out := make([]matrix.Assertion, 0, len(names))
	for _, name := range names {
		out = append(out, matrix.Assertion{Name: name, Message: reason})
	}
	return out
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

// waitForMarker polls the app's stderr until the script's `log <marker>` line appears.
// The app writes it as `[input] <marker>: …`.
func waitForMarker(stderrPath, marker string, timeout time.Duration) ([]gui.InputLine, bool) {
	deadline := time.Now().Add(timeout)
	for {
		lines := gui.ParseInputLines(readFileOrEmpty(stderrPath))
		for _, l := range lines {
			if l.Label == marker+":" {
				return lines, true
			}
		}
		if time.Now().After(deadline) {
			return lines, false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// itemCount returns the number of items of a successful list response.
func itemCount(res invoke.Result) (int, bool) {
	if res.Outcome != invoke.OutcomePass {
		return 0, false
	}
	items, ok := resultObject(res.Decoded)["items"].([]any)
	return len(items), ok
}

// libraryVisibleAssertion compares the song and playlist counts of the app's dump with the contract.
func libraryVisibleAssertion(lines []gui.InputLine, found bool, tracks, playlists invoke.Result) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.library-visible"}
	if !found {
		a.Message = "no [input] dumped marker: the script did not reach dump"
		return a
	}
	dumpText := ""
	for _, l := range lines {
		if l.Label == "dump" {
			dumpText = "dump " + l.Body
			break
		}
	}
	songs, pls, ok := gui.ParseDumpCounts(dumpText)
	if !ok {
		a.Message = fmt.Sprintf("no parsable dump line (got %q)", dumpText)
		return a
	}
	wantSongs, okT := itemCount(tracks)
	wantPlaylists, okP := itemCount(playlists)
	if !okT || !okP {
		a.Message = "contract listTracks or listPlaylists did not pass"
		return a
	}
	a.Pass = songs == wantSongs && pls == wantPlaylists
	a.Message = fmt.Sprintf("app dump songs=%d playlists=%d; contract listTracks=%d listPlaylists=%d", songs, pls, wantSongs, wantPlaylists)
	return a
}

// waitGone waits until pid has exited, up to limit. It returns the time waited and whether it exited.
func waitGone(pid int, limit time.Duration) (time.Duration, bool) {
	begun := time.Now()
	for processAlive(pid) {
		if time.Since(begun) > limit {
			return time.Since(begun), false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return time.Since(begun), true
}

// quitExitAssertion passes when the app exited within guiQuitLimit after the quit line.
func quitExitAssertion(d time.Duration, gone bool) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.quit.exit"}
	a.Pass = gone && d <= guiQuitLimit
	if gone {
		a.Message = fmt.Sprintf("process exited %.1f s after the quitting marker (limit %s)", d.Seconds(), guiQuitLimit)
	} else {
		a.Message = fmt.Sprintf("process still running %.1f s after the quitting marker (limit %s)", d.Seconds(), guiQuitLimit)
	}
	return a
}

// lockReleasedAssertion passes when no process holds the data folder's instance lock file.
func lockReleasedAssertion(dataDir string) matrix.Assertion {
	a := matrix.Assertion{Name: "gui.quit.lock-released"}
	lock := filepath.Join(dataDir, ".instance.lock")
	if _, err := os.Stat(lock); errors.Is(err, os.ErrNotExist) {
		a.Pass = true
		a.Message = "instance lock file is absent"
		return a
	}
	out, err := exec.Command("lsof", "-t", lock).Output()
	var exitErr *exec.ExitError
	if err != nil && errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(out) == 0 {
		a.Pass = true
		a.Message = "no process holds the instance lock file"
		return a
	}
	if err != nil {
		a.Message = "lsof failed: " + err.Error()
		return a
	}
	a.Message = fmt.Sprintf("instance lock file still open by pid(s) %s", strings.TrimSpace(string(out)))
	return a
}
