package matrix

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// Feature status values for legacy ledger rows. Precedence for operation rows:
// broken > unknown-target > unavailable > unverified > verified.
const (
	FeatureVerified      = "verified"
	FeatureBroken        = "broken"
	FeatureUnavailable   = "unavailable"
	FeatureUnverified    = "unverified"
	FeatureUnknownTarget = "unknown-target"
	FeatureNotApplicable = "not-applicable"
)

const ledgerColumns = 7

var ledgerColumnNames = []string{"source", "legacyName", "legacyRef", "disposition", "target", "phase3Unit", "reason"}

// LedgerRow is one data row of the legacy-feature ledger (p3-00/ledger.tsv).
type LedgerRow struct {
	Line        int
	Source      string
	LegacyName  string
	LegacyRef   string
	Disposition string
	Target      string
	Phase3Unit  string
	Reason      string
}

// LegacyFeature is one ledger row joined with the coverage matrix.
type LegacyFeature struct {
	Source         string   `json:"source"`
	LegacyName     string   `json:"legacyName"`
	LegacyRef      string   `json:"legacyRef"`
	Disposition    string   `json:"disposition"`
	Targets        []string `json:"targets"`
	Status         string   `json:"status"`
	UnknownTargets []string `json:"unknownTargets,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

// LegacySummary counts legacy features per status and per disposition.
type LegacySummary struct {
	Total         int            `json:"total"`
	Verified      int            `json:"verified"`
	Broken        int            `json:"broken"`
	Unavailable   int            `json:"unavailable"`
	Unverified    int            `json:"unverified"`
	UnknownTarget int            `json:"unknownTarget"`
	NotApplicable int            `json:"notApplicable"`
	ByDisposition map[string]int `json:"byDisposition"`
}

// ParseLedger reads the ledger TSV. The header must match exactly; blank lines
// are skipped; any other row must have exactly seven columns, and an operation
// row must name at least one target. Errors name the offending line.
func ParseLedger(r io.Reader) ([]LedgerRow, error) {
	sc := bufio.NewScanner(r)
	line := 0
	var rows []LedgerRow
	sawHeader := false
	for sc.Scan() {
		line++
		text := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(text) == "" {
			continue
		}
		cols := strings.Split(text, "\t")
		if !sawHeader {
			if !equalStrings(cols, ledgerColumnNames) {
				return nil, fmt.Errorf("ledger line %d: invalid header %q", line, text)
			}
			sawHeader = true
			continue
		}
		if len(cols) != ledgerColumns {
			return nil, fmt.Errorf("ledger line %d: want %d columns, got %d", line, ledgerColumns, len(cols))
		}
		row := LedgerRow{
			Line: line, Source: cols[0], LegacyName: cols[1], LegacyRef: cols[2],
			Disposition: cols[3], Target: cols[4], Phase3Unit: cols[5], Reason: cols[6],
		}
		if row.Disposition == "operation" && strings.TrimSpace(row.Target) == "" {
			return nil, fmt.Errorf("ledger line %d: operation row has an empty target", line)
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !sawHeader {
		return nil, fmt.Errorf("ledger: header missing")
	}
	return rows, nil
}

// ComputeLegacyFeatures gives every ledger row exactly one feature. Operation
// rows take their status from the classifications of their target operations
// (cells hold several ids separated by "|"); other dispositions are
// not-applicable and keep their disposition and reason.
func ComputeLegacyFeatures(rows []LedgerRow, ops []OperationResult) []LegacyFeature {
	classes := make(map[string]string, len(ops))
	for _, op := range ops {
		classes[op.ID] = op.Classification
	}
	out := make([]LegacyFeature, 0, len(rows))
	for _, row := range rows {
		f := LegacyFeature{
			Source: row.Source, LegacyName: row.LegacyName, LegacyRef: row.LegacyRef,
			Disposition: row.Disposition, Reason: row.Reason,
		}
		if row.Disposition == "operation" {
			f.Targets = strings.Split(row.Target, "|")
			f.Status, f.UnknownTargets = featureStatus(f.Targets, classes)
		} else {
			f.Status = FeatureNotApplicable
		}
		out = append(out, f)
	}
	return out
}

// SummariseLegacy counts features per status and per disposition.
func SummariseLegacy(features []LegacyFeature) LegacySummary {
	s := LegacySummary{Total: len(features), ByDisposition: map[string]int{}}
	for _, f := range features {
		s.ByDisposition[f.Disposition]++
		switch f.Status {
		case FeatureVerified:
			s.Verified++
		case FeatureBroken:
			s.Broken++
		case FeatureUnavailable:
			s.Unavailable++
		case FeatureUnverified:
			s.Unverified++
		case FeatureUnknownTarget:
			s.UnknownTarget++
		case FeatureNotApplicable:
			s.NotApplicable++
		}
	}
	return s
}

// featureStatus computes the status of an operation row from its targets' classes.
// Targets absent from classes are unknown. It also returns the unknown targets.
func featureStatus(targets []string, classes map[string]string) (string, []string) {
	var unknown []string
	hasFail, hasUnavailable, hasUnverified := false, false, false
	for _, id := range targets {
		class, ok := classes[id]
		if !ok {
			unknown = append(unknown, id)
			continue
		}
		switch class {
		case Fail:
			hasFail = true
		case Unavailable:
			hasUnavailable = true
		case Uncalled, Waived:
			hasUnverified = true
		}
	}
	switch {
	case hasFail:
		return FeatureBroken, unknown
	case len(unknown) > 0:
		return FeatureUnknownTarget, unknown
	case hasUnavailable:
		return FeatureUnavailable, unknown
	case hasUnverified:
		return FeatureUnverified, unknown
	default:
		return FeatureVerified, unknown
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
