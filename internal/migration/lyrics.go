package migration

import (
	"path/filepath"
	"regexp"
	"strings"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// legacyLyricsDir is the folder the legacy app keeps lyrics in, beside library.json.
const legacyLyricsDir = "Lyrics"

// invalidLyricsName mirrors the legacy file name sanitiser (internal/lyrics).
var invalidLyricsName = regexp.MustCompile(`[<>:"/\\|?*]`)

func isLegacyLyricsFile(name string) bool {
	return strings.HasSuffix(name, ".lrc") || strings.HasSuffix(name, ".txt")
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
			if _, ok := files[base+".lrc"]; ok {
				mainName, format = base+".lrc", "lrc"
			} else if _, ok := files[base+".txt"]; ok {
				mainName, format = base+".txt", "plain"
			}
			if mainName == "" {
				continue
			}
			text := files[mainName]
			// A blank main file is skipped, as the legacy lookup did.
			if strings.TrimSpace(text) == "" {
				continue
			}
			used[mainName] = true
			doc := apitypes.LyricsDocument{
				TrackId:   id,
				Revision:  "1",
				Available: true,
				Format:    pointer(apitypes.LyricsDocumentFormat(format)),
				Text:      pointer(text),
				Cues:      []apitypes.LyricsCue{},
			}
			if translation, name := legacyTranslation(files, base); name != "" {
				used[name] = true
				doc.Translation = pointer(translation)
			}
			p.add(storage.Lyrics, id, doc)
			break
		}
	}
	for _, name := range sortedKeys(files) {
		if !used[name] {
			p.issue("lyrics", "missing", legacyLyricsDir+"/"+name, "lyrics file matches no migrated track; retained in backup")
		}
	}
}

// legacyTranslation prefers <base>.ja.lrc over <base>.ja.txt. A blank .ja.lrc
// ends the lookup, as in the legacy app.
func legacyTranslation(files map[string]string, base string) (string, string) {
	if text, ok := files[base+".ja.lrc"]; ok {
		if strings.TrimSpace(text) != "" {
			return text, base + ".ja.lrc"
		}
		return "", ""
	}
	if text, ok := files[base+".ja.txt"]; ok && strings.TrimSpace(text) != "" {
		return text, base + ".ja.txt"
	}
	return "", ""
}
