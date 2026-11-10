// Package matrix turns per-call outcomes into one classification per contract
// operation, parses the waiver ledger, and writes the coverage report.
package matrix

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// Classification values. Worst outcome wins across calls: fail > unavailable > pass.
const (
	Pass        = "pass"
	Fail        = "fail"
	Unavailable = "unavailable"
	Waived      = "waived"
	Uncalled    = "uncalled"
)

const transportBridge = "bridge"

// Call is the recorded outcome of one invocation.
type Call struct {
	// Transport is "ipc" or "lan".
	Transport    string `json:"transport"`
	RequestID    string `json:"requestId"`
	Status       int    `json:"status"`
	ErrorCode    string `json:"errorCode,omitempty"`
	DurationMs   int64  `json:"durationMs"`
	Outcome      string `json:"outcome"`
	SchemaError  string `json:"schemaError,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	Message      string `json:"message,omitempty"`
}

// OperationResult is one row of the coverage matrix.
type OperationResult struct {
	ID             string   `json:"id"`
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	CallClass      string   `json:"callClass"`
	Transports     []string `json:"transports"`
	Classification string   `json:"classification"`
	WaiverReason   string   `json:"waiverReason,omitempty"`
	Note           string   `json:"note,omitempty"`
	Calls          []Call   `json:"calls"`
}

// Assertion is a scenario check, such as the migration count.
type Assertion struct {
	Name    string `json:"name"`
	Pass    bool   `json:"pass"`
	Message string `json:"message"`
}

// RunInfo records what the process lifecycle looked like.
type RunInfo struct {
	// Mode is ModeSynthetic or ModeCopy.
	Mode          string    `json:"mode"`
	Binary        string    `json:"binary"`
	DataDir       string    `json:"dataDir"`
	DataDirKept   bool      `json:"dataDirKept"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt"`
	ProcessExit   string    `json:"processExit"`
	SocketRemoved bool      `json:"socketRemoved"`
	// StartMs is the time from launching the product until its IPC socket answered.
	StartMs int64 `json:"startMs"`
}

// Summary counts classifications.
type Summary struct {
	Total       int `json:"total"`
	Pass        int `json:"pass"`
	Fail        int `json:"fail"`
	Unavailable int `json:"unavailable"`
	Waived      int `json:"waived"`
	Uncalled    int `json:"uncalled"`
}

// Report is the full run output.
type Report struct {
	Run        RunInfo           `json:"run"`
	Summary    Summary           `json:"summary"`
	Assertions []Assertion       `json:"assertions"`
	Operations []OperationResult `json:"operations"`
	// LegacyFeatures has one entry per legacy ledger row; empty when the ledger is disabled.
	LegacyFeatures []LegacyFeature `json:"legacyFeatures"`
	LegacySummary  LegacySummary   `json:"legacyFeatureSummary"`
	// GUI holds the GUI-mode capability lists; nil in the other modes.
	GUI *GUIDetail `json:"gui,omitempty"`
}

// GUIDetail records what the GUI mode read from the running app.
type GUIDetail struct {
	CapabilitiesAvailable   []string               `json:"capabilitiesAvailable"`
	CapabilitiesUnavailable []UnavailableOperation `json:"capabilitiesUnavailable"`
}

// UnavailableOperation is one operation getCapabilities reports as unavailable, with its reason code.
type UnavailableOperation struct {
	OperationID string `json:"operationId"`
	Reason      string `json:"reason"`
}

// Classify returns the classification for an operation given the outcomes of its
// calls. With no calls, a waived operation is waived and any other is uncalled.
func Classify(outcomes []string, waived bool) string {
	if len(outcomes) == 0 {
		if waived {
			return Waived
		}
		return Uncalled
	}
	worst := Pass
	for _, o := range outcomes {
		switch {
		case o == Fail:
			return Fail
		case o == Unavailable:
			worst = Unavailable
		}
	}
	return worst
}

// CalledWaivers returns the sorted operationIds that have a waiver and at least one
// recorded call. A waiver states that an operation is not run; calling it is a harness error.
func CalledWaivers(waivers map[string]string, calls map[string]int) []string {
	var out []string
	for id := range waivers {
		if calls[id] > 0 {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Run modes recorded in results.json and REPORT.md.
const (
	ModeSynthetic = "synthetic"
	ModeCopy      = "copy"
	ModeGUI       = "gui"
)

// ExitCodeFor applies the exit rule of one run mode. In synthetic mode every
// operation must be pass, unavailable or waived. In copy mode most operations are
// intentionally not called, so uncalled does not fail; fail and failed assertions do.
// It returns 2 for an unknown mode, which is a harness error.
func ExitCodeFor(mode string, ops []OperationResult, assertions []Assertion) int {
	switch mode {
	case ModeSynthetic:
		return ExitCode(ops, assertions)
	case ModeCopy, ModeGUI:
		for _, op := range ops {
			if op.Classification == Fail {
				return 1
			}
		}
		for _, a := range assertions {
			if !a.Pass {
				return 1
			}
		}
		return 0
	}
	return 2
}

// ExitCode returns 0 only when no operation is fail or uncalled and no assertion failed.
func ExitCode(ops []OperationResult, assertions []Assertion) int {
	for _, op := range ops {
		if op.Classification == Fail || op.Classification == Uncalled {
			return 1
		}
	}
	for _, a := range assertions {
		if !a.Pass {
			return 1
		}
	}
	return 0
}

// Summarise counts each classification.
func Summarise(ops []OperationResult) Summary {
	s := Summary{Total: len(ops)}
	for _, op := range ops {
		switch op.Classification {
		case Pass:
			s.Pass++
		case Fail:
			s.Fail++
		case Unavailable:
			s.Unavailable++
		case Waived:
			s.Waived++
		case Uncalled:
			s.Uncalled++
		}
	}
	return s
}

// ParseWaivers reads the waiver ledger: operationId, TAB, reason. known maps each
// operationId to its transports. A waiver for an unknown id, for an operation that
// is reachable over bridge, or a malformed or duplicate row is an error.
func ParseWaivers(r io.Reader, known map[string][]string) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(text) == "" || strings.HasPrefix(text, "#") {
			continue
		}
		parts := strings.SplitN(text, "\t", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return nil, fmt.Errorf("waivers.tsv line %d: want operationId<TAB>reason", line)
		}
		id, reason := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		transports, ok := known[id]
		if !ok {
			return nil, fmt.Errorf("waivers.tsv line %d: unknown operationId %q", line, id)
		}
		for _, t := range transports {
			if t == transportBridge {
				return nil, fmt.Errorf("waivers.tsv line %d: %q is reachable over bridge and cannot be waived", line, id)
			}
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("waivers.tsv line %d: duplicate operationId %q", line, id)
		}
		out[id] = reason
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// SortedOperations returns a copy ordered by operationId.
func SortedOperations(ops []OperationResult) []OperationResult {
	out := append([]OperationResult(nil), ops...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
