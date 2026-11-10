// Command e2everify runs the real product binary headlessly against a synthetic
// legacy data folder in a throwaway temp directory, calls contract operations over
// the local IPC socket, validates responses against the OpenAPI schema, and writes
// a coverage matrix over every registry operation.
//
// Usage: go run ./tools/e2everify --out <dir> [--binary <path>] [--keep] [--ledger <path>]
//
// The legacy-feature ledger is joined with the matrix for reporting only; its
// statuses do not change the exit code.
//
// Exit codes: 0 all operations pass, unavailable or waived and assertions pass;
// 1 at least one operation is fail or uncalled, or an assertion failed;
// 2 harness or infrastructure error (build, start, invalid waiver or legacy ledger).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/runner"
	"ux-music-sidecar/tools/e2everify/scenarios"
)

const (
	defaultOut    = "progress/api-redesign/verify/latest"
	waiverPath    = "tools/e2everify/waivers.tsv"
	defaultLedger = "progress/api-redesign/p3-00/ledger.tsv"
	exitHarness   = 2
)

func main() { os.Exit(run()) }

func run() int {
	outFlag := flag.String("out", defaultOut, "output directory; relative paths are resolved from the repository root")
	binaryFlag := flag.String("binary", "", "existing product binary; when empty the root package is built into a temp dir")
	keepFlag := flag.Bool("keep", false, "keep the temp data folder for inspection")
	ledgerFlag := flag.String("ledger", defaultLedger, "legacy feature ledger; relative paths are resolved from the repository root; empty disables the join")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root, err := repoRoot()
	if err != nil {
		return harness("locate repository root", err)
	}
	outDir := *outFlag
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(root, outDir)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return harness("create output directory", err)
	}
	known := knownTransports()
	waivers, err := loadWaivers(filepath.Join(root, waiverPath), known)
	if err != nil {
		return harness("read waivers", err)
	}

	var ledgerRows []matrix.LedgerRow
	if *ledgerFlag != "" {
		ledgerRows, err = loadLedger(resolvePath(root, *ledgerFlag))
		if err != nil {
			return harness("read legacy ledger", err)
		}
	}

	binary, cleanupBinary, err := resolveBinary(ctx, root, *binaryFlag)
	if err != nil {
		return harness("prepare product binary", err)
	}
	defer cleanupBinary()

	dataDir, err := os.MkdirTemp("/tmp", "uxv-")
	if err != nil {
		return harness("create data folder", err)
	}
	if !*keepFlag {
		defer os.RemoveAll(dataDir)
	}
	manifest, err := fixture.Generate(dataDir)
	if err != nil {
		return harness("generate fixture", err)
	}

	started := time.Now()
	logPath := filepath.Join(outDir, "process.log")
	proc, err := runner.Start(ctx, runner.Config{Binary: binary, DataDir: dataDir, LogPath: logPath})
	if err != nil {
		return harness("start product", err)
	}
	defer proc.Close()

	inv, err := invoke.New(runner.SocketPath(dataDir))
	if err != nil {
		return harness("create invoker", err)
	}
	sess := scenarios.NewSession(inv)
	sess.WatchProcess(proc)
	assertions := scenarios.Run(ctx, sess, manifest, logPath)
	if ctx.Err() != nil {
		return harness("interrupted", ctx.Err())
	}
	if called := matrix.CalledWaivers(waivers, callCounts(sess, waivers)); len(called) > 0 {
		return harness("waived operations were called", fmt.Errorf("%s", strings.Join(called, ", ")))
	}
	stopResult := proc.Stop()

	report := buildReport(sess, registry.Operations, waivers, assertions)
	report.LegacyFeatures = matrix.ComputeLegacyFeatures(ledgerRows, report.Operations)
	report.LegacySummary = matrix.SummariseLegacy(report.LegacyFeatures)
	report.Run = matrix.RunInfo{
		Binary:        binary,
		DataDir:       dataDir,
		DataDirKept:   *keepFlag,
		StartedAt:     started,
		FinishedAt:    time.Now(),
		ProcessExit:   stopResult.ExitDesc,
		SocketRemoved: stopResult.SocketRemoved,
	}
	if err := writeOutputs(outDir, report); err != nil {
		return harness("write outputs", err)
	}
	printSummary(os.Stdout, report, outDir)
	return matrix.ExitCode(report.Operations, report.Assertions)
}

// callCounts returns how many calls were recorded for each waived operation.
func callCounts(sess *scenarios.Session, waivers map[string]string) map[string]int {
	out := make(map[string]int, len(waivers))
	for id := range waivers {
		out[id] = len(sess.Outcomes(id))
	}
	return out
}

func buildReport(sess *scenarios.Session, ops []registry.Operation, waivers map[string]string, assertions []matrix.Assertion) matrix.Report {
	results := make([]matrix.OperationResult, 0, len(ops))
	for _, op := range ops {
		reason, waived := waivers[op.ID]
		outcomes := sess.Outcomes(op.ID)
		row := matrix.OperationResult{
			ID:             op.ID,
			Method:         op.Method,
			Path:           op.Path,
			CallClass:      string(op.CallClass),
			Transports:     transportStrings(op.Transports),
			Classification: matrix.Classify(outcomes, waived),
			Calls:          sess.Calls(op.ID),
		}
		if waived {
			row.WaiverReason = reason
		}
		if row.Classification == matrix.Uncalled {
			row.Note = uncalledNote(op, sess.Note(op.ID))
		}
		results = append(results, row)
	}
	report := matrix.Report{Assertions: assertions, Operations: results}
	report.Summary = matrix.Summarise(results)
	return report
}

// uncalledNote explains why V1-a did not call an operation.
func uncalledNote(op registry.Operation, scenarioNote string) string {
	switch {
	case scenarioNote != "":
		return scenarioNote
	case op.Method != "GET":
		return "V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う"
	case op.CallClass != registry.Query:
		return fmt.Sprintf("call class %q は V1-a の対象外（V1-b 以降）", op.CallClass)
	default:
		return "V1-a の読み取りスモークで呼ばれていない"
	}
}

func writeOutputs(outDir string, report matrix.Report) error {
	jf, err := os.Create(filepath.Join(outDir, "results.json"))
	if err != nil {
		return err
	}
	if err := matrix.WriteJSON(jf, report); err != nil {
		_ = jf.Close()
		return err
	}
	if err := jf.Close(); err != nil {
		return err
	}
	mf, err := os.Create(filepath.Join(outDir, "REPORT.md"))
	if err != nil {
		return err
	}
	defer mf.Close()
	return matrix.WriteMarkdown(mf, report)
}

func printSummary(w io.Writer, r matrix.Report, outDir string) {
	s := r.Summary
	fmt.Fprintf(w, "operations=%d pass=%d fail=%d unavailable=%d waived=%d uncalled=%d\n", s.Total, s.Pass, s.Fail, s.Unavailable, s.Waived, s.Uncalled)
	if l := r.LegacySummary; l.Total > 0 {
		fmt.Fprintf(w, "legacy rows=%d verified=%d broken=%d unavailable=%d unverified=%d unknown-target=%d not-applicable=%d\n", l.Total, l.Verified, l.Broken, l.Unavailable, l.Unverified, l.UnknownTarget, l.NotApplicable)
	}
	for _, a := range r.Assertions {
		fmt.Fprintf(w, "assertion %s pass=%t: %s\n", a.Name, a.Pass, a.Message)
	}
	fmt.Fprintf(w, "outputs: %s\n", outDir)
}

// resolvePath makes a relative path absolute against the repository root.
func resolvePath(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

func loadLedger(path string) ([]matrix.LedgerRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return matrix.ParseLedger(f)
}

func harness(what string, err error) int {
	fmt.Fprintf(os.Stderr, "e2everify: %s: %v\n", what, err)
	return exitHarness
}

func resolveBinary(ctx context.Context, root, given string) (string, func(), error) {
	if given != "" {
		abs, err := filepath.Abs(given)
		return abs, func() {}, err
	}
	dir, err := os.MkdirTemp("/tmp", "uxvbin-")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	bin := filepath.Join(dir, "uxm")
	if err := runner.Build(ctx, root, bin); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return bin, cleanup, nil
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.Contains(string(raw), "module ux-music-sidecar") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod for ux-music-sidecar not found above %s", dir)
		}
		dir = parent
	}
}

func knownTransports() map[string][]string {
	out := make(map[string][]string, len(registry.Operations))
	for _, op := range registry.Operations {
		out[op.ID] = transportStrings(op.Transports)
	}
	return out
}

func transportStrings(ts []registry.Transport) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, string(t))
	}
	return out
}

func loadWaivers(path string, known map[string][]string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return matrix.ParseWaivers(f, known)
}
