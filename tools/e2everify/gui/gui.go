// Package gui holds the pure helpers of the GUI verification mode: the launch
// refusal rule, parsing of the app's `[input]` stderr lines, the input-script
// writer and the playback checks. It never starts a process itself.
package gui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// fixtureMarker is the directory-name rule the app's DebugSafety enforces.
const fixtureMarker = "fixture-data"

// CheckLaunch refuses a launch unless the data path is a fixture folder and the
// UXM_USER_DATA_PATH override points at exactly that folder. Without the override
// the app would use the user's real library.
func CheckLaunch(envPath, dataDir string) error {
	if envPath == "" {
		return fmt.Errorf("UXM_USER_DATA_PATH is empty: refusing to launch without the override")
	}
	if envPath != dataDir {
		return fmt.Errorf("UXM_USER_DATA_PATH %q does not match the fixture data dir %q", envPath, dataDir)
	}
	if !strings.Contains(dataDir, fixtureMarker) {
		return fmt.Errorf("data dir %q is not a %s directory: refusing to launch", dataDir, fixtureMarker)
	}
	if strings.Contains(dataDir, "Application Support") {
		return fmt.Errorf("data dir %q lies in the user's Application Support: refusing to launch", dataDir)
	}
	return nil
}

// InputLine is one `[input] <command> <body>` line the app writes to stderr.
type InputLine struct {
	Label string
	Body  string
}

// ParseInputLines extracts the `[input]` lines from the app's stderr text.
func ParseInputLines(stderr string) []InputLine {
	var out []InputLine
	for _, line := range strings.Split(stderr, "\n") {
		rest, ok := strings.CutPrefix(line, "[input] ")
		if !ok {
			continue
		}
		label, body, _ := strings.Cut(rest, " ")
		out = append(out, InputLine{Label: label, Body: body})
	}
	return out
}

var dumpPattern = regexp.MustCompile(`songs=(\d+) playlists=\[([^\]]*)\]`)

// ParseDumpCounts reads the song and playlist counts from a `dump` line
// (the full line text, without the `[input] ` prefix). ok is false for other lines.
func ParseDumpCounts(line string) (songs, playlists int, ok bool) {
	if !strings.HasPrefix(line, "dump ") {
		return 0, 0, false
	}
	m := dumpPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, false
	}
	songs, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, 0, false
	}
	if strings.TrimSpace(m[2]) != "" {
		playlists = len(strings.Split(m[2], ", "))
	}
	return songs, playlists, true
}

var uiSongsPattern = regexp.MustCompile(`uiSongs=(\d+)`)

// ParseDumpUISongs reads uiSongs, the count of the app's own library index (what the UI shows),
// from a `dump` line. The songs= field is the legacy store's count and is not the UI count.
func ParseDumpUISongs(line string) (int, bool) {
	if !strings.HasPrefix(line, "dump ") {
		return 0, false
	}
	m := uiSongsPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

// DiagnosticLines returns up to max lines of text that mention any keyword (case-insensitive),
// in their original order. It is used to copy the app's play-count evidence into the run output.
func DiagnosticLines(text string, keywords []string, max int) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if len(out) >= max {
			break
		}
		lower := strings.ToLower(line)
		for _, k := range keywords {
			if strings.Contains(lower, strings.ToLower(k)) {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

// ScriptBuilder writes the line-based input script read by DebugInputScript.
// Arguments that would break the one-command-per-line format are an error.
type ScriptBuilder struct {
	lines []string
	err   error
}

func (b *ScriptBuilder) add(parts ...string) *ScriptBuilder {
	for _, p := range parts {
		if strings.ContainsAny(p, "\n\r") && b.err == nil {
			b.err = fmt.Errorf("script argument %q contains a line break", p)
		}
	}
	b.lines = append(b.lines, strings.Join(parts, " "))
	return b
}

// Log writes a `log <label>` line.
func (b *ScriptBuilder) Log(label string) *ScriptBuilder { return b.add("log", label) }

// Sleep writes a `sleep <seconds>` line.
func (b *ScriptBuilder) Sleep(seconds float64) *ScriptBuilder {
	return b.add("sleep", strconv.FormatFloat(seconds, 'g', -1, 64))
}

// Key writes a `key <name> [modifiers]` line.
func (b *ScriptBuilder) Key(name string, modifiers ...string) *ScriptBuilder {
	return b.add(append([]string{"key", name}, modifiers...)...)
}

// Dump writes a `dump <label>` line.
func (b *ScriptBuilder) Dump(label string) *ScriptBuilder { return b.add("dump", label) }

// Drop writes a `drop <path…>` line. The app splits arguments on spaces, so paths
// must not contain spaces.
func (b *ScriptBuilder) Drop(paths ...string) *ScriptBuilder {
	return b.add(append([]string{"drop"}, paths...)...)
}

// Call writes a `call <name> [args…]` line, the input script's direct debug call.
func (b *ScriptBuilder) Call(name string, args ...string) *ScriptBuilder {
	return b.add(append([]string{"call", name}, args...)...)
}

// Quit writes a `quit` line.
func (b *ScriptBuilder) Quit() *ScriptBuilder { return b.add("quit") }

// Err reports the first invalid argument, if any.
func (b *ScriptBuilder) Err() error { return b.err }

// String returns the script text with a trailing newline.
func (b *ScriptBuilder) String() string {
	if len(b.lines) == 0 {
		return ""
	}
	return strings.Join(b.lines, "\n") + "\n"
}

// PositionAdvanced reports whether the playback position moved forward by at
// least minDelta seconds between two reads.
func PositionAdvanced(before, after, minDelta float64) bool {
	return after-before >= minDelta
}

// CollapseRuns removes consecutive duplicates from a sequence of entry ids.
func CollapseRuns(seq []string) []string {
	var out []string
	for _, s := range seq {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// FollowsQueueOrder reports whether the observed entry sequence, with consecutive
// repeats collapsed, is a contiguous run of the queue (it may start mid-queue).
func FollowsQueueOrder(observed, queue []string) bool {
	run := CollapseRuns(observed)
	if len(run) == 0 {
		return false
	}
	start := -1
	for i, id := range queue {
		if id == run[0] {
			start = i
			break
		}
	}
	if start < 0 || start+len(run) > len(queue) {
		return false
	}
	for k, id := range run {
		if queue[start+k] != id {
			return false
		}
	}
	return true
}

// Contract writes a `contract <operationId> <json input>` line: one request through the app's in-process
// contract transport (DebugInputScript.contractCall). The JSON is the whole input, e.g. {"body":{...}}.
func (b *ScriptBuilder) Contract(operation, input string) *ScriptBuilder {
	return b.add("contract", operation, input)
}

var contractReplyPattern = regexp.MustCompile(`^(\w+): (?:status=(\d+)|failed:)`)

// ParseContractReply reads the body of a `[input] contract` line: the operation and, for a reply, its status.
// A failed request (for example the app's unsupported-operation error) parses with status 0.
func ParseContractReply(body string) (operation string, status int, ok bool) {
	m := contractReplyPattern.FindStringSubmatch(body)
	if m == nil {
		return "", 0, false
	}
	if m[2] != "" {
		status, _ = strconv.Atoi(m[2])
	}
	return m[1], status, true
}
