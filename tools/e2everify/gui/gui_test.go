package gui

import (
	"strings"
	"testing"
)

func TestCheckLaunchRefusesEmptyEnvironment(t *testing.T) {
	if err := CheckLaunch("", "/tmp/uxg-1/fixture-data"); err == nil {
		t.Fatal("empty UXM_USER_DATA_PATH must be refused")
	}
}

func TestCheckLaunchRefusesNonFixturePath(t *testing.T) {
	for _, p := range []string{"/Users/x/Library/Application Support/ux-music", "/tmp/uxg-1/data"} {
		if err := CheckLaunch(p, p); err == nil {
			t.Fatalf("path %q must be refused", p)
		}
	}
}

func TestCheckLaunchRefusesMismatchedEnvAndDataDir(t *testing.T) {
	if err := CheckLaunch("/tmp/uxg-1/fixture-data", "/tmp/uxg-2/fixture-data"); err == nil {
		t.Fatal("env and data dir must match")
	}
}

func TestCheckLaunchAcceptsFixturePath(t *testing.T) {
	p := "/tmp/uxg-1/fixture-data"
	if err := CheckLaunch(p, p); err != nil {
		t.Fatalf("fixture path refused: %v", err)
	}
}

func TestParseInputLinesExtractsLabelAndBody(t *testing.T) {
	stderr := "noise line\n[input] dump after-import: songs=6 playlists=[Mix=2]\n[input] log hello\n"
	got := ParseInputLines(stderr)
	if len(got) != 2 {
		t.Fatalf("want 2 input lines, got %d: %+v", len(got), got)
	}
	if got[0].Label != "dump" || !strings.HasPrefix(got[0].Body, "after-import:") {
		t.Fatalf("unexpected first line: %+v", got[0])
	}
	if got[1].Label != "log" || got[1].Body != "hello" {
		t.Fatalf("unexpected second line: %+v", got[1])
	}
}

func TestParseDumpCountsReadsSongsAndPlaylists(t *testing.T) {
	songs, playlists, ok := ParseDumpCounts("dump x: songs=6 playlists=[Mix=2, Late=0] shuffle=[] albumOrder=[]")
	if !ok || songs != 6 || playlists != 2 {
		t.Fatalf("got songs=%d playlists=%d ok=%v", songs, playlists, ok)
	}
}

func TestParseDumpCountsEmptyPlaylists(t *testing.T) {
	songs, playlists, ok := ParseDumpCounts("dump x: songs=0 playlists=[]")
	if !ok || songs != 0 || playlists != 0 {
		t.Fatalf("got songs=%d playlists=%d ok=%v", songs, playlists, ok)
	}
}

func TestParseDumpCountsRejectsOtherLines(t *testing.T) {
	if _, _, ok := ParseDumpCounts("state x: settings{}"); ok {
		t.Fatal("a state line is not a dump line")
	}
}

func TestScriptBuilderWritesOneCommandPerLine(t *testing.T) {
	var b ScriptBuilder
	b.Log("start").Sleep(1.5).Key("space").Dump("lib").Drop("/tmp/a b.wav").Quit()
	want := "log start\nsleep 1.5\nkey space\ndump lib\ndrop /tmp/a b.wav\nquit\n"
	if got := b.String(); got != want {
		t.Fatalf("script mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestScriptBuilderRejectsNewlinesInArguments(t *testing.T) {
	var b ScriptBuilder
	b.Log("bad\ncommand")
	if err := b.Err(); err == nil {
		t.Fatal("a newline inside an argument must be an error")
	}
}

func TestPositionAdvanced(t *testing.T) {
	if !PositionAdvanced(1.0, 1.5, 0.2) {
		t.Fatal("0.5 s advance should count")
	}
	if PositionAdvanced(1.0, 1.05, 0.2) {
		t.Fatal("0.05 s advance is below the minimum")
	}
	if PositionAdvanced(2.0, 1.0, 0.2) {
		t.Fatal("a backwards position is not an advance")
	}
}

func TestCollapseRuns(t *testing.T) {
	got := CollapseRuns([]string{"a", "a", "b", "b", "b", "c"})
	want := []string{"a", "b", "c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestFollowsQueueOrder(t *testing.T) {
	queue := []string{"t1", "t2", "t3", "t4", "t5", "t6"}
	if !FollowsQueueOrder([]string{"t1", "t1", "t2", "t3"}, queue) {
		t.Fatal("consecutive run from the queue head should match")
	}
	if !FollowsQueueOrder([]string{"t3", "t4"}, queue) {
		t.Fatal("a window starting mid-queue should match")
	}
	if FollowsQueueOrder([]string{"t1", "t3"}, queue) {
		t.Fatal("skipping an entry must not match")
	}
	if FollowsQueueOrder([]string{"zz"}, queue) {
		t.Fatal("an entry outside the queue must not match")
	}
}

func TestScriptBuilderCallJoinsArguments(t *testing.T) {
	var b ScriptBuilder
	b.Call("toggle-play").Call("play-title", "Alpha One")
	want := "call toggle-play\ncall play-title Alpha One\n"
	if got := b.String(); got != want {
		t.Fatalf("script mismatch:\n got %q\nwant %q", got, want)
	}
}

func TestParseDumpUISongsReadsTheUILibraryCount(t *testing.T) {
	line := "dump after-drop: songs=6 playlists=[Mix=2] shuffle=[] albumOrder=[] uiSongs=7 uiPlaylists=1 toast='-' modal=- copied=0 selected=0 route=library scanning=false"
	uiSongs, ok := ParseDumpUISongs(line)
	if !ok || uiSongs != 7 {
		t.Fatalf("got uiSongs=%d ok=%v, want 7 true", uiSongs, ok)
	}
}

func TestParseDumpUISongsRejectsLinesWithoutTheField(t *testing.T) {
	if _, ok := ParseDumpUISongs("dump x: songs=7 playlists=[]"); ok {
		t.Fatal("a dump line without uiSongs must not parse")
	}
	if _, ok := ParseDumpUISongs("state x: uiSongs=7"); ok {
		t.Fatal("a non-dump line must not parse")
	}
}

func TestDiagnosticLinesFiltersKeywordsCaseInsensitively(t *testing.T) {
	text := "boot ok\nAudio REPORT sent\nobservation accepted\nnoise\nsong ENDED\nadvance queue\n"
	got := DiagnosticLines(text, []string{"report", "observation", "ended", "finish", "advance"}, 200)
	want := []string{"Audio REPORT sent", "observation accepted", "song ENDED", "advance queue"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
	if capped := DiagnosticLines(text, []string{"report", "observation", "ended", "advance"}, 2); len(capped) != 2 {
		t.Fatalf("max not applied: %q", capped)
	}
}

func TestContractLineIsWrittenWithItsInputAsTheRest(t *testing.T) {
	var b ScriptBuilder
	b.Contract("createPairingInvitation", `{"body":{"mode":"qr"}}`).Contract("getCache", "{}")
	want := "contract createPairingInvitation {\"body\":{\"mode\":\"qr\"}}\ncontract getCache {}\n"
	if err := b.Err(); err != nil || b.String() != want {
		t.Fatalf("script %q err=%v", b.String(), err)
	}
}

func TestParseContractReplyReadsOperationStatusAndFailure(t *testing.T) {
	op, status, ok := ParseContractReply("getCache: status=200 bytes=812")
	if !ok || op != "getCache" || status != 200 {
		t.Fatalf("ok reply parsed as op=%q status=%d ok=%v", op, status, ok)
	}
	op, status, ok = ParseContractReply("createPairingInvitation: failed: 未対応の操作です: createPairingInvitation")
	if !ok || op != "createPairingInvitation" || status != 0 {
		t.Fatalf("failed reply parsed as op=%q status=%d ok=%v", op, status, ok)
	}
	if _, _, ok := ParseContractReply("dump library: songs=1"); ok {
		t.Fatal("a non-contract line must not parse")
	}
}
