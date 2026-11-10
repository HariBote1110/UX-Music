package scenarios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "30-lyrics", Run: runLyricsScenario}) }

// lyricsDoc is the decoded result of getLyrics, with the fields the scenario uses.
type lyricsDoc struct {
	revision, format, text, translation string
	cues                                int
}

func readLyrics(ctx context.Context, s *Session, trackID string) (lyricsDoc, bool) {
	r := resultOf(s.Call(ctx, "getLyrics", invoke.Input{PathParams: map[string]string{"id": trackID}}))
	if r == nil {
		return lyricsDoc{}, false
	}
	cues, _ := r["cues"].([]any)
	return lyricsDoc{
		revision:    str(r, "revision"),
		format:      str(r, "format"),
		text:        str(r, "text"),
		translation: str(r, "translation"),
		cues:        len(cues),
	}, true
}

// putLyrics sends a LyricsUpdate and returns the new revision, or "" when it did not pass.
func putLyrics(ctx context.Context, s *Session, trackID string, body map[string]any) string {
	r := resultOf(s.Call(ctx, "putLyrics", invoke.Input{PathParams: map[string]string{"id": trackID}, Body: body}))
	if r == nil {
		return ""
	}
	return str(r, "revision")
}

// runLyricsScenario covers the migrated lyrics, put (plain, lrc, translation and restore),
// and the upload-then-import route, with a read after each write.
func runLyricsScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	tracks, err := listTrackIDs(ctx, s)
	trackID, found := baselineTrackID(tracks)
	if err != nil || !found {
		c.expect("lyrics.tracks", false, "", fmt.Sprintf("baseline fixture track missing (%v)", err))
		return c.out
	}

	orig, ok := readLyrics(ctx, s, trackID)
	c.expect("lyrics.migrated", ok && orig.text != "",
		"the migrated .lrc lyrics are readable and non-empty",
		"the migrated lyrics are missing or empty")
	c.expect("lyrics.migrated-timed-cues", ok && orig.cues > 0,
		fmt.Sprintf("the migrated lyrics expose %d timed cue(s)", orig.cues),
		"the migrated lyrics expose no timed cues")
	if !ok {
		return c.out
	}
	origFormat := orig.format
	if origFormat == "" {
		origFormat = "plain"
	}
	restore := func() {
		body := map[string]any{"expectedRevision": "", "format": origFormat, "text": setString(orig.text)}
		if rev := restoreRevision(ctx, s, trackID); rev != "" {
			body["expectedRevision"] = rev
		}
		if orig.translation == "" {
			body["translation"] = clearValue()
		} else {
			body["translation"] = setString(orig.translation)
		}
		putLyrics(ctx, s, trackID, body)
	}
	defer restore()

	rev := orig.revision
	rev = putLyrics(ctx, s, trackID, map[string]any{"expectedRevision": rev, "format": "plain", "text": setString("e2e plain lyrics")})
	if rev == "" {
		c.expect("lyrics.put-plain", false, "", "putLyrics (plain) did not pass")
		return c.out
	}
	got, ok := readLyrics(ctx, s, trackID)
	c.expect("lyrics.put-plain-readback", ok && got.text == "e2e plain lyrics" && got.format == "plain",
		"putLyrics (plain) reads back",
		fmt.Sprintf("plain readback: %+v", got))

	rev = putLyrics(ctx, s, trackID, map[string]any{"expectedRevision": rev, "format": "lrc", "text": setString("[00:01.00]e2e line\n")})
	got, ok = readLyrics(ctx, s, trackID)
	c.expect("lyrics.put-lrc-readback", rev != "" && ok && got.format == "lrc" && got.cues > 0,
		"putLyrics (lrc) reads back with timed cues",
		fmt.Sprintf("lrc readback: %+v (revision %q)", got, rev))

	rev = putLyrics(ctx, s, trackID, map[string]any{
		"expectedRevision":  rev,
		"format":            "plain",
		"text":              setString("e2e plain lyrics"),
		"translation":       setString("e2e translation"),
		"translationFormat": "plain",
	})
	got, ok = readLyrics(ctx, s, trackID)
	c.expect("lyrics.translation-readback", rev != "" && ok && got.translation == "e2e translation",
		"putLyrics stores a translation",
		fmt.Sprintf("translation readback: %+v", got))

	importLyricsViaUpload(ctx, s, trackID, &c)

	s.Call(ctx, "exportLyrics", invoke.Input{PathParams: map[string]string{"id": trackID}})
	return c.out
}

// restoreRevision returns the current lyrics revision, for the restore write.
func restoreRevision(ctx context.Context, s *Session, trackID string) string {
	got, ok := readLyrics(ctx, s, trackID)
	if !ok {
		return ""
	}
	return got.revision
}

// importLyricsViaUpload uploads a text file, commits it, imports it onto a track, and reads it back.
func importLyricsViaUpload(ctx context.Context, s *Session, trackID string, c *checks) {
	body := []byte("e2e imported lyrics\n")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	size := strconv.Itoa(len(body))

	up := resultOf(s.Call(ctx, "createUpload", invoke.Input{Body: map[string]any{
		"purpose": "lyrics", "byteSize": size, "sha256": digest, "contentType": "text/plain",
	}}))
	if up == nil {
		c.expect("lyrics.import-upload", false, "", "createUpload did not pass")
		return
	}
	uploadID := str(up, "uploadId")
	s.Call(ctx, "writeUpload", invoke.Input{
		PathParams: map[string]string{"id": uploadID},
		Headers:    map[string]string{"Upload-Offset": "0"},
		Raw:        body,
	})
	committed := s.Call(ctx, "commitUpload", invoke.Input{
		PathParams: map[string]string{"id": uploadID},
		Body:       map[string]any{"expectedByteSize": size, "sha256": digest},
	})
	if committed.Outcome != invoke.OutcomePass {
		c.expect("lyrics.import-commit", false, "", "commitUpload did not pass: "+committed.Message)
		return
	}
	started := s.Call(ctx, "importLyrics", invoke.Input{Body: map[string]any{
		"mappings": []map[string]any{{"trackId": trackID, "uploadId": uploadID}},
	}})
	jobID, err := startJob(started, "importLyrics")
	if err == nil {
		err = finishJob(ctx, s, jobID, "importLyrics")
	}
	if err != nil {
		c.expect("lyrics.import", false, "", err.Error())
		return
	}
	got, ok := readLyrics(ctx, s, trackID)
	c.expect("lyrics.import-readback", ok && got.text == string(body),
		"importLyrics replaces the lyrics with the uploaded text",
		fmt.Sprintf("lyrics after import: %q", got.text))

	// A second upload is cancelled before use, to exercise cancelUpload.
	extra := resultOf(s.Call(ctx, "createUpload", invoke.Input{Body: map[string]any{
		"purpose": "lyrics", "byteSize": size, "sha256": digest, "contentType": "text/plain",
	}}))
	if extra != nil {
		s.Call(ctx, "cancelUpload", invoke.Input{
			PathParams: map[string]string{"id": str(extra, "uploadId")},
			Body:       map[string]any{"id": str(extra, "uploadId")},
		})
	}
}
