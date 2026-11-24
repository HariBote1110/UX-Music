package lyricsservice

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

var lrcStamp = regexp.MustCompile(`^\[(\d+):([0-5]\d)(?:[.:](\d{1,3}))?\]`)
var subtitleStamp = regexp.MustCompile(`^(?:(\d{2,}):)?([0-5]\d):([0-5]\d)[.,](\d{3})$`)
var subtitleBlocks = regexp.MustCompile(`\n[\t ]*\n+`)

func normaliseText(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\r", "\n")
}
func parse(format, text string) ([]api.LyricsCue, error) {
	if !utf8.ValidString(text) {
		return nil, apicore.InvalidRequest()
	}
	text = normaliseText(text)
	switch format {
	case "plain":
		return []api.LyricsCue{}, nil
	case "lrc":
		return parseLRC(text)
	case "srt", "vtt":
		return parseSubtitles(format, text)
	default:
		return nil, apicore.InvalidRequest()
	}
}

// ParseCues returns the cues putLyrics stores for text in format. The legacy
// migration uses it so that migrated documents carry the same cues as saved ones.
func ParseCues(format, text string) ([]api.LyricsCue, error) {
	return parse(format, text)
}

// parseLRC never rejects a file. Lines without a readable time tag (metadata
// such as [Key: value], untimed text, malformed tags) are skipped, and a
// malformed [offset:] is ignored, so the timed lines are still used.
func parseLRC(text string) ([]api.LyricsCue, error) {
	cues := []api.LyricsCue{}
	offset := 0.0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[offset:") && strings.HasSuffix(line, "]") {
			value := strings.TrimSuffix(strings.TrimPrefix(line, "[offset:"), "]")
			if n, e := strconv.ParseInt(strings.TrimSpace(value), 10, 64); e == nil {
				offset = float64(n) / 1000
			}
			continue
		}
		times, rest, ok := leadingLRCTimes(line)
		if !ok {
			continue
		}
		for _, start := range times {
			cues = append(cues, api.LyricsCue{StartSeconds: start, Text: rest})
		}
	}
	for i := range cues {
		cues[i].StartSeconds = math.Max(0, cues[i].StartSeconds+offset)
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].StartSeconds < cues[j].StartSeconds })
	return cues, nil
}

// leadingLRCTimes reads the time tags at the start of an LRC line and returns
// their start times in seconds with the remaining text. ok is false when the
// line has no readable time tag.
func leadingLRCTimes(line string) (times []float64, rest string, ok bool) {
	for {
		m := lrcStamp.FindStringSubmatch(line)
		if m == nil {
			break
		}
		minutes, e := strconv.ParseUint(m[1], 10, 32)
		if e != nil {
			return nil, "", false
		}
		seconds, _ := strconv.Atoi(m[2])
		fraction := 0.0
		if m[3] != "" {
			fraction, _ = strconv.ParseFloat("0."+m[3], 64)
		}
		times = append(times, float64(minutes)*60+float64(seconds)+fraction)
		line = line[len(m[0]):]
	}
	return times, line, len(times) > 0
}
func subtitleTime(text string) (float64, error) {
	m := subtitleStamp.FindStringSubmatch(text)
	if m == nil {
		return 0, apicore.InvalidRequest()
	}
	hours := uint64(0)
	var e error
	if m[1] != "" {
		hours, e = strconv.ParseUint(m[1], 10, 32)
		if e != nil {
			return 0, apicore.InvalidRequest()
		}
	}
	minutes, _ := strconv.Atoi(m[2])
	seconds, _ := strconv.Atoi(m[3])
	millis, _ := strconv.Atoi(m[4])
	return float64(hours)*3600 + float64(minutes)*60 + float64(seconds) + float64(millis)/1000, nil
}
func parseSubtitles(format, text string) ([]api.LyricsCue, error) {
	cues := []api.LyricsCue{}
	text = strings.TrimSpace(text)
	if text == "" {
		return cues, nil
	}
	if format == "vtt" {
		lines := strings.SplitN(text, "\n", 2)
		if lines[0] != "WEBVTT" && !strings.HasPrefix(lines[0], "WEBVTT ") && !strings.HasPrefix(lines[0], "WEBVTT\t") {
			return nil, apicore.InvalidRequest()
		}
		if len(lines) == 1 {
			return cues, nil
		}
		text = strings.TrimSpace(lines[1])
	}
	// Blank lines delimit cues; whitespace-only lines count as blank too.
	blocks := subtitleBlocks.Split(text, -1)
	for _, block := range blocks {
		lines := strings.Split(strings.TrimSpace(block), "\n")
		if len(lines) == 0 || lines[0] == "" {
			continue
		}
		if format == "vtt" && (lines[0] == "NOTE" || strings.HasPrefix(lines[0], "NOTE ") || lines[0] == "STYLE" || lines[0] == "REGION") {
			continue
		}
		// The timing line is the first line carrying an arrow; cue identifiers
		// precede it. A WebVTT block without one is not a cue at all — most
		// commonly the header metadata (Kind:, Language:, …) that follows the
		// signature — so it is skipped rather than rejecting the whole file.
		timing := -1
		for i, line := range lines {
			if strings.Contains(line, "-->") {
				timing = i
				break
			}
		}
		if timing < 0 {
			if format == "vtt" {
				continue
			}
			return nil, apicore.InvalidRequest()
		}
		if format == "srt" && timing > 0 {
			// SRT permits a single numeric cue identifier before the timing line.
			if timing != 1 {
				return nil, apicore.InvalidRequest()
			}
			if _, e := strconv.ParseUint(strings.TrimSpace(lines[0]), 10, 32); e != nil {
				return nil, apicore.InvalidRequest()
			}
		}
		parts := strings.SplitN(lines[timing], "-->", 2)
		endFields := strings.Fields(parts[1])
		if len(endFields) == 0 {
			return nil, apicore.InvalidRequest()
		}
		start, e := subtitleTime(strings.TrimSpace(parts[0]))
		if e != nil {
			return nil, e
		}
		end, e := subtitleTime(endFields[0])
		if e != nil || end < start {
			return nil, apicore.InvalidRequest()
		}
		cues = append(cues, api.LyricsCue{StartSeconds: start, EndSeconds: &end, Text: strings.Join(lines[timing+1:], "\n")})
	}
	return cues, nil
}
func timestamp(seconds float64, separator string) string {
	ms := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, (ms/60000)%60, (ms/1000)%60, separator, ms%1000)
}
func render(d api.LyricsDocument) (string, error) {
	// Preserve source formatting and metadata when the original text is stored.
	if d.Text != nil {
		return *d.Text, nil
	}
	format := "plain"
	if d.Format != nil {
		format = string(*d.Format)
	}
	var b strings.Builder
	if format == "vtt" {
		b.WriteString("WEBVTT\n\n")
	}
	for i, c := range d.Cues {
		switch format {
		case "plain":
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(c.Text)
		case "lrc":
			ms := int64(math.Round(c.StartSeconds * 1000))
			fmt.Fprintf(&b, "[%02d:%02d.%03d]%s\n", ms/60000, (ms/1000)%60, ms%1000, c.Text)
		case "srt", "vtt":
			if c.EndSeconds == nil {
				return "", apicore.MediaFormatUnavailable()
			}
			separator := "."
			if format == "srt" {
				separator = ","
				fmt.Fprintf(&b, "%d\n", i+1)
			}
			fmt.Fprintf(&b, "%s --> %s\n%s\n\n", timestamp(c.StartSeconds, separator), timestamp(*c.EndSeconds, separator), c.Text)
		default:
			return "", apicore.InvalidRequest()
		}
	}
	return b.String(), nil
}
