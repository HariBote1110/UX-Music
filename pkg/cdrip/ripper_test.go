package cdrip

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCDScanDeviceErrors(t *testing.T) {
	const banner = "cd-paranoia III release 10.2 (September 11, 2008)\n"
	const noDisc = "CD が見つかりません。ディスクを入れてから再読込してください。"
	const driveBusy = "CD を読み込めません。ほかのアプリ（ミュージックなど）が CD を使っていないか確認してから再読込してください。"
	type testCase struct {
		name    string
		output  string
		message string
		want    error
	}
	tests := []testCase{
		{"libcdio 2.2.0", banner + "++ WARN: cdio_get_default_device() - No CD/DVD/BD media - returning NULL\nUnable find or access a CD-ROM drive with an audio CD in it.\n", noDisc, ErrNoDisc},
		{"media warning", "++ WARN: cdio_get_default_device() - No CD/DVD/BD media - returning NULL", noDisc, ErrNoDisc},
		{"unable find", "Unable find or access a CD-ROM drive with an audio CD in it.", noDisc, ErrNoDisc},
		{"unable to find", "Unable to find or access a CD-ROM drive with an audio CD in it.", noDisc, ErrNoDisc},
		{"busy opening device", banner + "Unable to open /dev/rdisk4: Resource busy\n", driveBusy, ErrDriveBusy},
		{"busy before no disc", "Unable to open /dev/rdisk4: Resource busy\nUnable find or access a CD-ROM drive with an audio CD in it.\n", driveBusy, ErrDriveBusy},
	}
	for _, phrase := range []string{"no disc", "no medium", "no cdrom", "no cd-rom", "unable to open disc", "unable to find an audio cd", "unable to open cdrom drive", "could not find any cd-rom drive", "no audio cd", "no drive"} {
		tests = append(tests, testCase{phrase, phrase, noDisc, ErrNoDisc})
	}
	for _, tt := range tests {
		for _, variant := range []struct{ name, output string }{{"original", tt.output}, {"uppercase", strings.ToUpper(tt.output)}} {
			t.Run(tt.name+"/"+variant.name, func(t *testing.T) {
				r := &Ripper{RunCommand: func(_ context.Context, name string, args ...string) ([]byte, error) {
					if name != "cdparanoia" || len(args) != 1 || args[0] != "-Q" {
						t.Fatalf("unexpected command: %s %v", name, args)
					}
					return []byte(variant.output), errors.New("exit status 1")
				}}
				tracks, err := r.GetTrackList()
				if err == nil || err.Error() != tt.message {
					t.Fatalf("GetTrackList() error = %v; want %q", err, tt.message)
				}
				if !errors.Is(err, tt.want) {
					t.Fatalf("GetTrackList() error = %v; want sentinel %v", err, tt.want)
				}
				if len(tracks) != 0 {
					t.Fatalf("GetTrackList() tracks = %v; want none", tracks)
				}
			})
		}
	}
}

// requirePOSIXShellScripts skips tests that stand in for cdparanoia/ffmpeg
// with `#!/bin/sh` scripts, which Windows cannot execute directly. Windows
// builds do not bundle cdparanoia, so the fallback path is not used there.
func requirePOSIXShellScripts(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake cdparanoia/ffmpeg are POSIX shell scripts, which Windows cannot execute")
	}
}

func TestSanitize(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello World", "Hello World"},
		{"AC/DC", "AC_DC"},
		{"What?", "What_"},
		{"<Invalid>", "_Invalid_"},
	}

	for _, test := range tests {
		got := sanitize(test.input)
		if got != test.expected {
			t.Errorf("sanitize(%q) = %q; want %q", test.input, got, test.expected)
		}
	}
}

func TestParseTrackList(t *testing.T) {
	output := `
Ripping from sector       0 (track  1 [0:00.00])
          to sector   19213 (track  1 [4:16.13])

outputting to rip_123_track1.wav

 (== PROGRESS == [                              | 000275 00 ] == :^D * ==)   
									
  1. 19214
  2. 15432
  3. 20000
`
	tracks := parseTrackList(output)
	if len(tracks) != 3 {
		t.Errorf("Expected 3 tracks, got %d", len(tracks))
	}
	if len(tracks) > 0 {
		if tracks[0].Number != 1 || tracks[0].Sectors != 19214 {
			t.Errorf("Track 1 mismatch: %+v", tracks[0])
		}
	}
}

func TestRipperReportsProgressOnCdparanoiaFallback(t *testing.T) {
	requirePOSIXShellScripts(t)
	dir := t.TempDir()
	cdparanoia := filepath.Join(dir, "cdparanoia")
	script := "#!/bin/sh\n"
	script += "if [ \"$1\" = \"-Q\" ]; then printf '  1. 2\\n'; exit 0; fi\n"
	script += "out=\"$3\"\n"
	script += "dd if=/dev/zero of=\"$out\" bs=44 count=1 2>/dev/null\n"
	script += "sleep 0.5\n"
	script += "dd if=/dev/zero bs=2352 count=1 >> \"$out\" 2>/dev/null\n"
	script += "sleep 0.5\n"
	script += "dd if=/dev/zero bs=2352 count=1 >> \"$out\" 2>/dev/null\n"
	if err := os.WriteFile(cdparanoia, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	ffmpeg := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\nlast=\"\"\nfor arg in \"$@\"; do last=\"$arg\"; done\ncp \"$2\" \"$last\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRipper(cdparanoia, ffmpeg, dir)
	progress := make(chan RipProgress, 16)
	_, err := r.StartRip([]Track{{Number: 1, Title: "test", Artist: "artist", Sectors: 2}}, RipOptions{Format: "wav"}, dir, progress)
	if err != nil {
		t.Fatal(err)
	}
	close(progress)
	var sawRipping bool
	for event := range progress {
		if event.Status == "ripping" && event.Percent > 0 && event.Percent < 95 {
			sawRipping = true
		}
	}
	if !sawRipping {
		t.Fatal("cdparanoia fallback emitted no intermediate ripping progress")
	}
}
