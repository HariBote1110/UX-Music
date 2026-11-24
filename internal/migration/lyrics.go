package migration

import (
	"path/filepath"
	"regexp"
	"strings"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/lyricsservice"
	"ux-music-sidecar/internal/storage"
)

// legacyLyricsDir is the folder the legacy app keeps lyrics in, beside library.json.
const legacyLyricsDir = "Lyrics"

// invalidLyricsName mirrors the legacy file name sanitiser (internal/lyrics).
var invalidLyricsName = regexp.MustCompile(`[<>:"/\\|?*]`)

// isLegacyLyricsFile reports whether a Lyrics/ file is one the migration imports
// by its extension. Extensions match case-insensitively.
func isLegacyLyricsFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".lrc" || ext == ".txt"
}

// lyricsKind names the kind of a Lyrics/ file that is not imported, for its issue.
func lyricsKind(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".sync.json") {
		return "sync.json (LyricsSync)"
	}
	if ext := filepath.Ext(name); ext != "" {
		return ext
	}
	return "no extension"
}

// findLyricsFile returns the legacy file named base+ext. The base name matches
// exactly; the extension matches case-insensitively. An exact-case name wins,
// otherwise the first match in name order is used.
func findLyricsFile(files map[string]string, base, ext string) (string, bool) {
	if _, ok := files[base+ext]; ok {
		return base + ext, true
	}
	for _, name := range sortedKeys(files) {
		if strings.HasPrefix(name, base) && strings.EqualFold(name[len(base):], ext) {
			return name, true
		}
	}
	return "", false
}

// lyricsCandidates lists the names a track is looked up by: the audio path stem,
// then the title. The legacy app used the same order and stopped at the first hit.
func lyricsCandidates(song map[string]any) []string {
	var out []string
	if path := strings.TrimSpace(textValue(song["path"])); path != "" {
		name := path[strings.LastIndexAny(path, `/\`)+1:]
		if dot := strings.LastIndex(name, "."); dot > 0 {
			name = name[:dot]
		}
		if stem := strings.TrimSpace(name); stem != "" {
			out = append(out, stem)
		}
	}
	if title := strings.TrimSpace(textValue(song["title"])); title != "" {
		if len(out) == 0 || out[0] != title {
			out = append(out, title)
		}
	}
	return out
}

// lyricsFileBase converts a candidate name into the base name the legacy app
// looked up on disk: underscores become spaces, then invalid characters are replaced.
func lyricsFileBase(candidate string) string {
	return invalidLyricsName.ReplaceAllString(strings.ReplaceAll(candidate, "_", " "), "_")
}

// lyrics attaches the legacy Lyrics/ files to migrated tracks as stored lyrics
// documents. Files that no track uses stay in the backup and raise an issue.
func (p *planner) lyrics() {
	files := map[string]string{}
	for _, name := range sortedKeys(p.result.inputs) {
		if filepath.Dir(name) == legacyLyricsDir {
			files[filepath.Base(name)] = string(p.result.inputs[name])
		}
	}
	used := map[string]bool{}
	for _, id := range p.trackOrder {
		for _, candidate := range lyricsCandidates(p.songs[id]) {
			base := lyricsFileBase(candidate)
			mainName, format := "", ""
			if name, ok := findLyricsFile(files, base, ".lrc"); ok {
				mainName, format = name, "lrc"
			} else if name, ok := findLyricsFile(files, base, ".txt"); ok {
				mainName, format = name, "plain"
			}
			if mainName == "" {
				continue
			}
			text := files[mainName]
			// A blank main file is skipped, as the legacy lookup did. It was
			// still selected for this track, so account for it here instead of
			// letting the sweep below report it as matching no track.
			if strings.TrimSpace(text) == "" {
				if !used[mainName] {
					used[mainName] = true
					p.issue("lyrics", "invalid", legacyLyricsDir+"/"+mainName, "lyrics file is blank; skipped")
				}
				continue
			}
			used[mainName] = true
			// Cues come from the same parser putLyrics uses, so a migrated document reads like a saved one.
			cues, e := lyricsservice.ParseCues(format, text)
			if e != nil {
				cues = []apitypes.LyricsCue{}
				p.issue("lyrics", "invalid", legacyLyricsDir+"/"+mainName, "lyrics file is not valid for its format; text kept without timing")
			}
			doc := apitypes.LyricsDocument{
				TrackId:   id,
				Revision:  "1",
				Available: true,
				Format:    pointer(apitypes.LyricsDocumentFormat(format)),
				Text:      pointer(text),
				Cues:      cues,
			}
			if translation, name := legacyTranslation(files, base); name != "" {
				used[name] = true
				doc.Translation = pointer(translation)
				// .ja.lrc is timed and aligned by time; .ja.txt is aligned by position.
				translationFormat := apitypes.LyricsDocumentTranslationFormat("plain")
				if strings.HasSuffix(strings.ToLower(name), ".ja.lrc") {
					translationFormat = "lrc"
				}
				doc.TranslationFormat = &translationFormat
			}
			p.add(storage.Lyrics, id, doc)
			break
		}
	}
	for _, name := range sortedKeys(files) {
		switch {
		case used[name]:
		case isLegacyLyricsFile(name):
			p.issue("lyrics", "missing", legacyLyricsDir+"/"+name, "lyrics file matches no migrated track; retained in backup")
		default:
			p.issue("lyrics", "invalid", legacyLyricsDir+"/"+name, "legacy lyrics kind "+lyricsKind(name)+" is not imported; retained in backup")
		}
	}
}

// legacyTranslation prefers <base>.ja.lrc over <base>.ja.txt. A blank .ja.lrc
// ends the lookup, as in the legacy app.
func legacyTranslation(files map[string]string, base string) (string, string) {
	if name, ok := findLyricsFile(files, base, ".ja.lrc"); ok {
		if text := files[name]; strings.TrimSpace(text) != "" {
			return text, name
		}
		return "", ""
	}
	if name, ok := findLyricsFile(files, base, ".ja.txt"); ok && strings.TrimSpace(files[name]) != "" {
		return files[name], name
	}
	return "", ""
}
