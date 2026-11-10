package matrix

import (
	"bytes"
	"strings"
	"testing"
)

func TestReportNamesRunModeAtTop(t *testing.T) {
	for _, mode := range []string{ModeSynthetic, ModeCopy} {
		var buf bytes.Buffer
		r := Report{Run: RunInfo{Mode: mode}}
		if err := WriteMarkdown(&buf, r); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(buf.String(), "\n")
		if len(lines) < 3 || !strings.Contains(lines[2], "実行モード: "+mode) {
			t.Errorf("mode %s: third line %q does not name the run mode", mode, lines[2])
		}
	}
}

func TestRunInfoCarriesMode(t *testing.T) {
	r := RunInfo{Mode: ModeCopy}
	if r.Mode != "copy" {
		t.Errorf("RunInfo.Mode = %q, want copy", r.Mode)
	}
}

func TestReportStatesStartDuration(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, Report{Run: RunInfo{Mode: ModeCopy, StartMs: 46123}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "- 起動時間（IPC 応答まで）: 46.1 s") {
		t.Errorf("report does not state the start duration:\n%s", buf.String())
	}
}
