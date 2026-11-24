package librarymetadata

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// TaglibIO operates on audio files; Service supplies isolated working copies.
type TaglibIO struct{}

func recoverTags(err *error) {
	if v := recover(); v != nil {
		*err = fmt.Errorf("tag processing failed: %v", v)
	}
}
func (TaglibIO) Read(ctx context.Context, path string) (out TagData, err error) {
	defer recoverTags(&err)
	if e := ctx.Err(); e != nil {
		return out, e
	}
	info, e := os.Stat(path)
	if e != nil {
		return out, e
	}
	if !info.Mode().IsRegular() {
		return out, apicore.MediaFormatUnavailable()
	}
	tags, e := taglib.ReadTags(path)
	if e != nil {
		return out, e
	}
	props, e := taglib.ReadProperties(path)
	if e != nil {
		return out, e
	}
	text := func(key string) string { return strings.Join(tags[key], " / ") }
	number := func(key string) *int {
		v := text(key)
		v, _, _ = strings.Cut(v, "/")
		n, e := strconv.Atoi(strings.TrimSpace(v))
		if e != nil || n <= 0 {
			return nil
		}
		return &n
	}
	m := api.TrackMetadata{ArtistText: text("ARTIST"), AlbumArtistText: text("ALBUMARTIST"), ComposerText: text("COMPOSER"), GenreText: text("GENRE"), Genres: append([]string{}, tags["GENRE"]...), Composers: []api.Credit{}, TrackNumber: number("TRACKNUMBER"), TrackTotal: number("TRACKTOTAL"), DiscNumber: number("DISCNUMBER"), DiscTotal: number("DISCTOTAL"), OriginalTechnicalMetadata: api.OriginalTechnicalMetadata{Format: formatName(path), FormatLabel: props.Format}}
	for _, v := range tags["COMPOSER"] {
		m.Composers = append(m.Composers, api.Credit{Name: v})
	}
	for _, pair := range []struct {
		key   string
		total **int
	}{{"TRACKNUMBER", &m.TrackTotal}, {"DISCNUMBER", &m.DiscTotal}} {
		if _, total, ok := strings.Cut(text(pair.key), "/"); ok {
			n, e := strconv.Atoi(strings.TrimSpace(total))
			if e == nil && n > 0 {
				*pair.total = &n
			}
		}
	}
	date := text("DATE")
	if len(date) >= 4 {
		year, e := strconv.Atoi(date[:4])
		if e == nil && year > 0 {
			m.ReleaseDate = &api.PartialDate{Year: year, Precision: "year"}
		}
	}
	sampleRate := int(props.SampleRate)
	bitDepth := int(props.BitDepth)
	size := strconv.FormatInt(info.Size(), 10)
	m.OriginalTechnicalMetadata.SampleRateHz = &sampleRate
	m.OriginalTechnicalMetadata.BitDepth = &bitDepth
	m.OriginalTechnicalMetadata.ByteSize = &size
	if props.InnerCodec == "alac" {
		m.OriginalTechnicalMetadata.Format = "alac"
	}
	if m.ReleaseDate != nil && len(date) >= 7 {
		month, e := strconv.Atoi(date[5:7])
		if e == nil && month >= 1 && month <= 12 {
			m.ReleaseDate.Month = &month
			m.ReleaseDate.Precision = "month"
		}
	}
	if m.ReleaseDate != nil && m.ReleaseDate.Month != nil && len(date) >= 10 {
		day, e := strconv.Atoi(date[8:10])
		if e == nil && day >= 1 && day <= 31 {
			m.ReleaseDate.Day = &day
			m.ReleaseDate.Precision = "day"
		}
	}
	out = TagData{Title: text("TITLE"), Album: text("ALBUM"), Metadata: m, HasArtwork: len(props.Images) > 0, BitrateBitsPerSecond: int(props.BitRate) * 1000, DurationSeconds: props.Length.Seconds()}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3", ".m4a", ".flac", ".ogg", ".opus":
		out.Writable = props.Length > 0 && props.SampleRate > 0 && props.Channels > 0
	}
	if info.Mode().Perm()&0222 == 0 {
		out.Writable = false
	}
	if !out.Writable {
		out.UnwritableReason = "audio format or file permissions do not permit tag writeback"
	}
	return out, nil
}
func formatName(path string) api.OriginalTechnicalMetadataFormat {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "mp3"
	case ".flac":
		return "flac"
	case ".m4a":
		return "aac"
	case ".ogg":
		return "ogg"
	case ".opus":
		return "opus"
	case ".wav":
		return "wav"
	}
	return "unknown"
}
func (TaglibIO) Write(ctx context.Context, path string, w TagWrite) (err error) {
	defer recoverTags(&err)
	if e := ctx.Err(); e != nil {
		return e
	}
	before, e := (TaglibIO{}).Read(ctx, path)
	if e != nil {
		return e
	}
	if !before.Writable {
		return apicore.MediaFormatUnavailable()
	}
	tr := api.Track{Title: before.Title, Metadata: before.Metadata}
	if e = applyPatch(&tr, w.Patch); e != nil {
		return e
	}
	keys := map[string]string{"title": "TITLE", "artistText": "ARTIST", "albumArtistText": "ALBUMARTIST", "composerText": "COMPOSER", "genreText": "GENRE", "trackNumber": "TRACKNUMBER", "trackTotal": "TRACKTOTAL", "discNumber": "DISCNUMBER", "discTotal": "DISCTOTAL", "releaseDate": "DATE", "composers": "COMPOSER", "genres": "GENRE"}
	m := fields(tr.Metadata)
	m["title"] = tr.Title
	changes := map[string][]string{}
	patchKeys := make([]string, 0)
	for key := range fields(w.Patch) {
		patchKeys = append(patchKeys, key)
	}
	slices.Sort(patchKeys)
	for _, key := range patchKeys {
		tag, ok := keys[key]
		if !ok {
			continue
		}
		values := []string{}
		value := m[key]
		switch v := value.(type) {
		case string:
			if v != "" {
				values = append(values, v)
			}
		case float64:
			values = append(values, strconv.Itoa(int(v)))
		case []any:
			for _, v := range v {
				if name, ok := v.(string); ok {
					values = append(values, name)
				} else if c, ok := v.(map[string]any); ok {
					if name, ok := c["name"].(string); ok {
						values = append(values, name)
					}
				}
			}
		case map[string]any:
			year := int(v["year"].(float64))
			date := fmt.Sprintf("%04d", year)
			if month, ok := v["month"].(float64); ok {
				date += fmt.Sprintf("-%02d", int(month))
			}
			if day, ok := v["day"].(float64); ok {
				date += fmt.Sprintf("-%02d", int(day))
			}
			values = append(values, date)
		}
		changes[tag] = values
	}
	// An explicitly supplied text field takes precedence over the matching list.
	for field, tag := range map[string]string{"composerText": "COMPOSER", "genreText": "GENRE"} {
		if _, exists := fields(w.Patch)[field]; exists {
			text, _ := m[field].(string)
			changes[tag] = []string{}
			if text != "" {
				changes[tag] = []string{text}
			}
		}
	}
	if w.Album != nil {
		changes["ALBUM"] = []string{*w.Album}
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".mp3" || ext == ".m4a" {
		for _, pair := range []struct{ num, total, key, totalKey string }{{"trackNumber", "trackTotal", "TRACKNUMBER", "TRACKTOTAL"}, {"discNumber", "discTotal", "DISCNUMBER", "DISCTOTAL"}} {
			_, n := changes[pair.key]
			_, total := changes[pair.totalKey]
			if !n && !total {
				continue
			}
			if pv, ok := fields(w.Patch)[pair.num].(map[string]any); ok && pv["kind"] == "clear" {
				// The combined frame holds both values, so clearing the number
				// removes the frame; combining would otherwise write "0" (or
				// "0/total") and leave a bogus number behind instead.
				changes[pair.key] = []string{}
				delete(changes, pair.totalKey)
				continue
			}
			number := 0
			count := 0
			if v, ok := m[pair.num].(float64); ok {
				number = int(v)
			}
			if v, ok := m[pair.total].(float64); ok {
				count = int(v)
			}
			value := strconv.Itoa(number)
			if count > 0 {
				value += "/" + strconv.Itoa(count)
			}
			changes[pair.key] = []string{value}
			delete(changes, pair.totalKey)
		}
	}
	if len(changes) > 0 {
		if e = taglib.WriteTags(path, changes, 0); e != nil {
			return e
		}
	}
	if w.Artwork != nil {
		if len(*w.Artwork) == 0 {
			props, e := taglib.ReadProperties(path)
			if e != nil {
				return e
			}
			for i := len(props.Images) - 1; i >= 0; i-- {
				if e = taglib.WriteImageOptions(path, nil, i, "", "", ""); e != nil {
					return e
				}
			}
		} else if e = taglib.WriteImage(path, *w.Artwork); e != nil {
			return e
		}
	}
	after, e := taglib.ReadTags(path)
	if e != nil {
		return e
	}
	for key, want := range changes {
		if strings.Join(after[key], " / ") != strings.Join(want, " / ") {
			return fmt.Errorf("tag verification failed: %s", key)
		}
	}
	if w.Artwork != nil {
		image, e := taglib.ReadImage(path)
		if e != nil {
			return e
		}
		if !bytes.Equal(image, *w.Artwork) {
			return fmt.Errorf("artwork verification failed")
		}
	}
	return ctx.Err()
}
