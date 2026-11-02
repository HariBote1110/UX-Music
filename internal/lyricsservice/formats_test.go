package lyricsservice

import (
	"reflect"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
)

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

func TestFormatValidation(t *testing.T) {
	for _, tc := range []struct{ format, text string }{
		{"plain", string([]byte{0xff})},
		{"lrc", "[00:99.00]bad"},
		{"lrc", "[offset:invalid]\n[00:01.00]bad"},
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
