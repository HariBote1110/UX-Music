package matrix

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ledgerHeader = "source\tlegacyName\tlegacyRef\tdisposition\ttarget\tphase3Unit\treason\n"

func TestParseLedgerAcceptsHeaderAndMultiTargetCells(t *testing.T) {
	in := ledgerHeader +
		"lanRoute\t/v1/media\tserver/x.go:10\toperation\tresolveMedia|readMedia\tP3-01\t\n" +
		"\n" +
		"lanRoute\t/embed\tserver/embed_host.go:129\tdeleted\t-\t-\tremoved\n"
	rows, err := ParseLedger(strings.NewReader(in))
	if err != nil {
		t.Fatalf("ParseLedger: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (blank line skipped)", len(rows))
	}
	if rows[0].Line != 2 || rows[0].LegacyName != "/v1/media" || rows[0].Target != "resolveMedia|readMedia" {
		t.Fatalf("row 0 = %+v", rows[0])
	}
	if rows[1].Line != 4 || rows[1].Disposition != "deleted" || rows[1].Reason != "removed" {
		t.Fatalf("row 1 = %+v", rows[1])
	}
}

func TestParseLedgerRejectsWrongHeader(t *testing.T) {
	_, err := ParseLedger(strings.NewReader("source\tlegacyName\n"))
	if err == nil || !strings.Contains(err.Error(), "header") {
		t.Fatalf("err = %v, want header error", err)
	}
}

func TestParseLedgerMalformedRowNamesLine(t *testing.T) {
	in := ledgerHeader +
		"lanRoute\t/a\tserver/a.go:1\toperation\tlistTracks\tP3-01\t\n" +
		"lanRoute\t/b\tserver/b.go:2\toperation\tlistTracks\n"
	_, err := ParseLedger(strings.NewReader(in))
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("err = %v, want error naming line 3", err)
	}
}

func TestParseLedgerRejectsEmptyOperationTarget(t *testing.T) {
	in := ledgerHeader + "lanRoute\t/a\tserver/a.go:1\toperation\t\tP3-01\t\n"
	if _, err := ParseLedger(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v, want error naming line 2", err)
	}
}

func TestFeatureStatusPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		targets []string
		classes map[string]string // operationId -> classification; absent means not in registry
		want    string
	}{
		{"all pass", []string{"a", "b"}, map[string]string{"a": Pass, "b": Pass}, FeatureVerified},
		{"one fail", []string{"a", "b"}, map[string]string{"a": Pass, "b": Fail}, FeatureBroken},
		{"fail beats unknown", []string{"a", "ghost"}, map[string]string{"a": Fail}, FeatureBroken},
		{"unknown beats unavailable", []string{"ghost", "a"}, map[string]string{"a": Unavailable}, FeatureUnknownTarget},
		{"unavailable", []string{"a", "b"}, map[string]string{"a": Pass, "b": Unavailable}, FeatureUnavailable},
		{"uncalled", []string{"a", "b"}, map[string]string{"a": Pass, "b": Uncalled}, FeatureUnverified},
		{"waived", []string{"a"}, map[string]string{"a": Waived}, FeatureUnverified},
		{"unavailable beats unverified", []string{"a", "b"}, map[string]string{"a": Uncalled, "b": Unavailable}, FeatureUnavailable},
		{"unknown only", []string{"ghost"}, map[string]string{}, FeatureUnknownTarget},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, _ := featureStatus(c.targets, c.classes)
			if got != c.want {
				t.Fatalf("featureStatus(%v) = %s, want %s", c.targets, got, c.want)
			}
		})
	}
}

func TestComputeLegacyFeaturesListsUnknownTargets(t *testing.T) {
	rows := []LedgerRow{
		{Source: "lanRoute", LegacyName: "/v1/x", LegacyRef: "s.go:1", Disposition: "operation", Target: "listTracks|ghostOp"},
	}
	ops := []OperationResult{{ID: "listTracks", Classification: Pass}}
	got := ComputeLegacyFeatures(rows, ops)
	if len(got) != 1 {
		t.Fatalf("features = %d, want 1 (no row dropped)", len(got))
	}
	if got[0].Status != FeatureUnknownTarget {
		t.Fatalf("status = %s, want unknown-target", got[0].Status)
	}
	if len(got[0].UnknownTargets) != 1 || got[0].UnknownTargets[0] != "ghostOp" {
		t.Fatalf("unknownTargets = %v, want [ghostOp]", got[0].UnknownTargets)
	}
}

func TestComputeLegacyFeaturesNotApplicableKeepsDisposition(t *testing.T) {
	rows := []LedgerRow{
		{Source: "event", LegacyName: "x", LegacyRef: "e.go:1", Disposition: "event", Target: "someKind"},
		{Source: "lanRoute", LegacyName: "/embed", LegacyRef: "e.go:2", Disposition: "deleted", Target: "-", Reason: "A01 removed"},
	}
	got := ComputeLegacyFeatures(rows, nil)
	for _, f := range got {
		if f.Status != FeatureNotApplicable {
			t.Fatalf("%s status = %s, want not-applicable", f.LegacyName, f.Status)
		}
	}
	if got[1].Disposition != "deleted" || got[1].Reason != "A01 removed" {
		t.Fatalf("deleted feature = %+v", got[1])
	}
}

func TestSummariseLegacyCountsEveryRow(t *testing.T) {
	features := []LegacyFeature{
		{Status: FeatureVerified, Disposition: "operation"},
		{Status: FeatureBroken, Disposition: "operation"},
		{Status: FeatureUnavailable, Disposition: "operation"},
		{Status: FeatureUnverified, Disposition: "operation"},
		{Status: FeatureUnknownTarget, Disposition: "operation"},
		{Status: FeatureNotApplicable, Disposition: "deleted"},
		{Status: FeatureNotApplicable, Disposition: "schema"},
	}
	s := SummariseLegacy(features)
	if s.Total != 7 || s.Verified != 1 || s.Broken != 1 || s.Unavailable != 1 || s.Unverified != 1 || s.UnknownTarget != 1 || s.NotApplicable != 2 {
		t.Fatalf("summary = %+v", s)
	}
	if s.ByDisposition["deleted"] != 1 || s.ByDisposition["schema"] != 1 {
		t.Fatalf("byDisposition = %v", s.ByDisposition)
	}
}

// The expected row count is computed here from the file itself, so adding or
// removing legacy rows never requires editing this test.
func TestRealLedgerEveryDataRowBecomesOneFeature(t *testing.T) {
	path := filepath.Join("..", "..", "..", "progress", "api-redesign", "p3-00", "ledger.tsv")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := -1
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		want++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if want <= 0 {
		t.Fatalf("expected data rows, counted %d", want)
	}

	f2, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	rows, err := ParseLedger(f2)
	if err != nil {
		t.Fatalf("ParseLedger(real ledger): %v", err)
	}
	if len(rows) != want {
		t.Fatalf("parsed %d rows, file has %d data rows", len(rows), want)
	}
	features := ComputeLegacyFeatures(rows, nil)
	if len(features) != want {
		t.Fatalf("features = %d, want %d", len(features), want)
	}
	s := SummariseLegacy(features)
	if sum := s.Verified + s.Broken + s.Unavailable + s.Unverified + s.UnknownTarget + s.NotApplicable; sum != want || s.Total != want {
		t.Fatalf("status counts sum to %d (total %d), want %d", sum, s.Total, want)
	}
}

func TestWriteMarkdownListsLegacyFeaturesByLegacyName(t *testing.T) {
	features := []LegacyFeature{
		{Source: "appMethod", LegacyName: "playTrack", LegacyRef: "app.go:1", Disposition: "operation", Targets: []string{"commandPlayback"}, Status: FeatureBroken},
		{Source: "lanRoute", LegacyName: "/v1/ghost", LegacyRef: "s.go:2", Disposition: "operation", Targets: []string{"noSuchOp"}, Status: FeatureUnknownTarget, UnknownTargets: []string{"noSuchOp"}},
		{Source: "lanRoute", LegacyName: "/embed", LegacyRef: "s.go:3", Disposition: "deleted", Status: FeatureNotApplicable, Reason: "A01 removed"},
	}
	r := Report{Operations: []OperationResult{}, LegacyFeatures: features, LegacySummary: SummariseLegacy(features)}
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, r); err != nil {
		t.Fatalf("WriteMarkdown: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"## 旧機能との突き合わせ", "playTrack", "/v1/ghost", "noSuchOp", "A01 removed"} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
}
