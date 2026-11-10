package matrix

import (
	"bytes"
	"strings"
	"testing"
)

func TestClassifyWorstOutcomeWins(t *testing.T) {
	cases := []struct {
		name     string
		outcomes []string
		waived   bool
		want     string
	}{
		{"no calls, not waived", nil, false, Uncalled},
		{"no calls, waived", nil, true, Waived},
		{"all pass", []string{Pass, Pass}, false, Pass},
		{"pass and unavailable", []string{Pass, Unavailable}, false, Unavailable},
		{"unavailable and fail", []string{Unavailable, Fail}, false, Fail},
		{"pass then fail", []string{Pass, Fail, Pass}, false, Fail},
		{"single fail", []string{Fail}, false, Fail},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Classify(c.outcomes, c.waived); got != c.want {
				t.Fatalf("Classify(%v, %v) = %s, want %s", c.outcomes, c.waived, got, c.want)
			}
		})
	}
}

func TestExitCodeRule(t *testing.T) {
	pass := []OperationResult{{ID: "a", Classification: Pass}, {ID: "b", Classification: Unavailable}, {ID: "c", Classification: Waived}}
	if got := ExitCode(pass, nil); got != 0 {
		t.Errorf("all pass/unavailable/waived: exit = %d, want 0", got)
	}
	if got := ExitCode(append(pass, OperationResult{ID: "d", Classification: Uncalled}), nil); got != 1 {
		t.Errorf("with uncalled: exit = %d, want 1", got)
	}
	if got := ExitCode(append(pass, OperationResult{ID: "d", Classification: Fail}), nil); got != 1 {
		t.Errorf("with fail: exit = %d, want 1", got)
	}
	if got := ExitCode(pass, []Assertion{{Name: "migration", Pass: false}}); got != 1 {
		t.Errorf("failed assertion: exit = %d, want 1", got)
	}
	if got := ExitCode(pass, []Assertion{{Name: "migration", Pass: true}}); got != 0 {
		t.Errorf("passed assertion: exit = %d, want 0", got)
	}
}

func TestSummariseCountsEveryClassification(t *testing.T) {
	ops := []OperationResult{
		{Classification: Pass}, {Classification: Pass}, {Classification: Fail},
		{Classification: Unavailable}, {Classification: Waived}, {Classification: Uncalled},
	}
	s := Summarise(ops)
	if s.Total != 6 || s.Pass != 2 || s.Fail != 1 || s.Unavailable != 1 || s.Waived != 1 || s.Uncalled != 1 {
		t.Fatalf("summary = %+v", s)
	}
}

func TestParseWaiversAcceptsLanOnlyRows(t *testing.T) {
	known := map[string][]string{
		"lanThing":    {"lan", "wails"},
		"bridgeThing": {"bridge", "lan"},
	}
	in := "# comment\n\nlanThing\tlan-only (V1-b)\n"
	got, err := ParseWaivers(strings.NewReader(in), known)
	if err != nil {
		t.Fatalf("ParseWaivers: %v", err)
	}
	if got["lanThing"] != "lan-only (V1-b)" || len(got) != 1 {
		t.Fatalf("waivers = %v", got)
	}
}

func TestParseWaiversRejectsUnknownOperationID(t *testing.T) {
	_, err := ParseWaivers(strings.NewReader("noSuchOp\tlan-only (V1-b)\n"), map[string][]string{"lanThing": {"lan"}})
	if err == nil || !strings.Contains(err.Error(), "noSuchOp") {
		t.Fatalf("err = %v, want unknown id error naming noSuchOp", err)
	}
}

func TestParseWaiversRejectsIPCReachableOperation(t *testing.T) {
	known := map[string][]string{"bridgeThing": {"bridge", "lan"}}
	if _, err := ParseWaivers(strings.NewReader("bridgeThing\tnot needed\n"), known); err == nil {
		t.Fatal("waiving an operation that supports bridge must be an error")
	}
}

func TestParseWaiversRejectsMalformedRows(t *testing.T) {
	known := map[string][]string{"lanThing": {"lan"}}
	for _, in := range []string{"lanThing only-one-column\n", "lanThing\t\n", "lanThing\tx\nlanThing\ty\n"} {
		if _, err := ParseWaivers(strings.NewReader(in), known); err == nil {
			t.Errorf("ParseWaivers(%q): want error", in)
		}
	}
}

func TestWriteJSONContainsEveryOperation(t *testing.T) {
	var buf bytes.Buffer
	r := Report{Operations: []OperationResult{{ID: "listTracks", Classification: Pass}}}
	if err := WriteJSON(&buf, r); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if !strings.Contains(buf.String(), `"listTracks"`) || !strings.Contains(buf.String(), `"pass"`) {
		t.Fatalf("json = %s", buf.String())
	}
}
