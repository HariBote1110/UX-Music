package lyricsservice

import (
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
)

// lrcMillis is the expected start of a timestamp in milliseconds, built from the
// timestamp parts (minutes, seconds, and the fraction digits as written).
func lrcMillis(minutes, seconds int, fraction string) int64 {
	for len(fraction) < 3 {
		fraction += "0"
	}
	hundredths, _ := strconv.ParseInt(fraction[:3], 10, 64)
	return int64(minutes*60+seconds)*1000 + hundredths
}

type lrcExpect struct {
	millis int64
	text   string
}

func TestLRCTolerantParsing(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []lrcExpect
	}{
		{"mm:ss", "[01:02]alpha", []lrcExpect{{lrcMillis(1, 2, ""), "alpha"}}},
		{"mm:ss.x", "[00:01.5]alpha", []lrcExpect{{lrcMillis(0, 1, "5"), "alpha"}}},
		{"mm:ss.xx", "[00:01.25]alpha", []lrcExpect{{lrcMillis(0, 1, "25"), "alpha"}}},
		{"mm:ss.xxx", "[00:01.250]alpha", []lrcExpect{{lrcMillis(0, 1, "250"), "alpha"}}},
		{"mm:ss:xx colon before fraction", "[01:02:25]alpha", []lrcExpect{{lrcMillis(1, 2, "25"), "alpha"}}},
		{"mm:ss:xxx colon before fraction", "[01:02:250]alpha", []lrcExpect{{lrcMillis(1, 2, "250"), "alpha"}}},
		{"colon and dot forms in one file", "[00:01:50]alpha\n[00:02.00]beta\n", []lrcExpect{{lrcMillis(0, 1, "50"), "alpha"}, {lrcMillis(0, 2, ""), "beta"}}},
		{"multiple colon-form tags on one line", "[00:01:00][00:02.5]alpha", []lrcExpect{{lrcMillis(0, 1, ""), "alpha"}, {lrcMillis(0, 2, "5"), "alpha"}}},
		{"unfamiliar capitalised metadata is skipped", "[Title: alpha]\n[Length: 3:10]\n[Lyricist: beta]\n[00:01.00]gamma\n", []lrcExpect{{lrcMillis(0, 1, ""), "gamma"}}},
		{"classic metadata still skipped", "[ar:alpha]\n[00:01.00]beta", []lrcExpect{{lrcMillis(0, 1, ""), "beta"}}},
		{"file with only metadata yields no cues", "[Title: alpha]\nbeta\ngamma\n", []lrcExpect{}},
		{"untimed text line is dropped", "[00:01.00]alpha\nbeta without tag\n[00:02.00]gamma", []lrcExpect{{lrcMillis(0, 1, ""), "alpha"}, {lrcMillis(0, 2, ""), "gamma"}}},
		{"malformed offset is ignored", "[offset:abc]\n[00:01.00]alpha", []lrcExpect{{lrcMillis(0, 1, ""), "alpha"}}},
		{"empty offset is ignored", "[offset:]\n[00:01.00]alpha", []lrcExpect{{lrcMillis(0, 1, ""), "alpha"}}},
		{"fractional offset is ignored", "[offset:1.5]\n[00:01.00]alpha", []lrcExpect{{lrcMillis(0, 1, ""), "alpha"}}},
		{"seconds out of range is untimed", "[00:99.00]alpha", []lrcExpect{}},
		{"minutes overflow is untimed", "[99999999999:00.00]alpha", []lrcExpect{}},
		{"h:mm:ss is not accepted as a timestamp", "[1:02:03.00]alpha", []lrcExpect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cues, e := parse("lrc", tc.text)
			if e != nil {
				t.Fatalf("file rejected: %v", e)
			}
			if len(cues) != len(tc.want) {
				t.Fatalf("cues=%+v want %d cues", cues, len(tc.want))
			}
			for i, w := range tc.want {
				if math.Abs(cues[i].StartSeconds-float64(w.millis)/1000) > 1e-9 || cues[i].Text != w.text {
					t.Fatalf("cue %d=%+v want %dms %q", i, cues[i], w.millis, w.text)
				}
				valid(t, "LyricsCue", cues[i])
			}
		})
	}
}

func TestTimedFormatRendering(t *testing.T) {
	start := (time.Second + 250*time.Millisecond).Seconds()
	end := (2*time.Second + 500*time.Millisecond).Seconds()
	for _, format := range []api.LyricsDocumentFormat{"lrc", "srt", "vtt"} {
		t.Run(string(format), func(t *testing.T) {
			cue := api.LyricsCue{StartSeconds: start, Text: "歌詞"}
			if format != "lrc" {
				cue.EndSeconds = &end
			}
			document := api.LyricsDocument{TrackId: "track", Revision: "1", Available: true, Format: &format, Cues: []api.LyricsCue{cue}}
			valid(t, "LyricsDocument", document)
			text, e := render(document)
			if e != nil {
				t.Fatal(e)
			}
			parsed, e := parse(string(format), text)
			if e != nil || !reflect.DeepEqual(parsed, document.Cues) {
				t.Fatalf("round trip %q: %+v %v", text, parsed, e)
			}
		})
	}
}

func TestVTTHeaderMetadataIsSkipped(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"header block", "WEBVTT\nKind: captions\nLanguage: en\n\n00:00:01.000 --> 00:00:02.500\nalpha\n\n00:00:03.000 --> 00:00:04.000\nbeta\n"},
		{"single header line", "WEBVTT\nKind: captions\n\n00:00:01.000 --> 00:00:02.500\nalpha\n"},
		{"tab signature with header text", "WEBVTT\tKind: captions\n\n00:00:01.000 --> 00:00:02.500\nalpha\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cues, e := parse("vtt", tc.text)
			if e != nil {
				t.Fatalf("file rejected: %v", e)
			}
			if len(cues) == 0 || cues[0].Text != "alpha" || cues[0].StartSeconds != 1 {
				t.Fatalf("cues=%+v", cues)
			}
		})
	}
}

func TestVTTNoteBlockIsNotACue(t *testing.T) {
	text := "WEBVTT\n\nNOTE\n00:00:00.000 --> 00:00:01.000\ncomment\n\n00:00:01.000 --> 00:00:02.000\nalpha\n"
	cues, e := parse("vtt", text)
	if e != nil {
		t.Fatal(e)
	}
	if len(cues) != 1 || cues[0].Text != "alpha" {
		t.Fatalf("cues=%+v", cues)
	}
}

func TestSubtitleTimingWhitespace(t *testing.T) {
	for _, tc := range []struct{ name, format, text string }{
		{"srt padded identifier and arrow", "srt", "1 \n00:00:01,000  -->  00:00:02,000\nalpha"},
		{"srt tab arrow", "srt", "1\n00:00:01,000\t-->\t00:00:02,000\nalpha"},
		{"vtt padded arrow", "vtt", "WEBVTT\n\n00:00:01.000  -->  00:00:02.000\nalpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cues, e := parse(tc.format, tc.text)
			if e != nil {
				t.Fatalf("file rejected: %v", e)
			}
			if len(cues) != 1 || cues[0].Text != "alpha" || cues[0].StartSeconds != 1 {
				t.Fatalf("cues=%+v", cues)
			}
		})
	}
}

func TestFormatValidation(t *testing.T) {
	for _, tc := range []struct{ format, text string }{
		{"plain", string([]byte{0xff})},
		{"srt", "1\n00:00:02,000 --> 00:00:01,000\nbad"},
		{"vtt", "00:01.000 --> 00:02.000\nmissing header"},
	} {
		_, e := parse(tc.format, tc.text)
		expectCode(t, e, "invalid_request")
	}
	cues, e := parse("lrc", "\ufeff[ar:Artist]\r\n[offset:250]\r\n[00:03.00][00:01.00]歌詞")
	if e != nil {
		t.Fatal(e)
	}
	for i, duration := range []time.Duration{time.Second + 250*time.Millisecond, 3*time.Second + 250*time.Millisecond} {
		if len(cues) != 2 || cues[i].StartSeconds != duration.Seconds() || cues[i].Text != "歌詞" {
			t.Fatalf("cues=%+v", cues)
		}
		valid(t, "LyricsCue", cues[i])
	}
}
