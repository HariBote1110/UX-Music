package lyrics

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"ux-music-sidecar/internal/config"
)

var invalidCharsRe = regexp.MustCompile(`[<>:"/\\|?*]`)

// SanitizeFileName converts invalid characters to underscores
func SanitizeFileName(name string) string {
	return invalidCharsRe.ReplaceAllString(name, "_")
}

func GetLyricsDir() string {
	dir := filepath.Join(config.GetUserDataPath(), "Lyrics")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		os.MkdirAll(dir, 0755)
	}
	return dir
}

func FindLyrics(targetName string) (map[string]string, error) {
	lyricsDir := GetLyricsDir()
	// The primary convention treats "_" in a target name as a space, matching
	// the legacy resolver. A file saved under a name that keeps its underscores
	// (SaveLrcFile preserves them) is tried as a fallback so it stays findable.
	bases := []string{SanitizeFileName(strings.ReplaceAll(targetName, "_", " "))}
	if alt := SanitizeFileName(targetName); alt != bases[0] {
		bases = append(bases, alt)
	}

	// readErr remembers the first read failure on an existing file. A failed
	// .lrc still falls through to .txt, but if nothing else is readable the
	// failure is reported instead of being mistaken for "no lyrics".
	var readErr error

	for _, ext := range []string{"lrc", "txt"} {
		for _, base := range bases {
			path := filepath.Join(lyricsDir, base+"."+ext)
			st, err := os.Stat(path)
			if err != nil || st.IsDir() {
				continue
			}
			content, err := os.ReadFile(path)
			if err != nil {
				if readErr == nil {
					readErr = fmt.Errorf("failed to read lyrics file %q: %w", path, err)
				}
				continue
			}
			return attachJaTranslation(lyricsDir, base, ext, string(content))
		}
	}

	if readErr != nil {
		return nil, readErr
	}
	return nil, nil // Not found
}

// attachJaTranslation adds optional {base}.ja.lrc (preferred) or {base}.ja.txt when present.
func attachJaTranslation(lyricsDir, sanitizedBase, mainType, mainContent string) (map[string]string, error) {
	res := map[string]string{
		"type":           mainType,
		"content":        mainContent,
		"lyricsFileBase": sanitizedBase,
	}
	// A translation that cannot be read never fails the call: an unreadable
	// .ja.lrc falls through to .ja.txt, and main lyrics are still returned.
	jaLrc := filepath.Join(lyricsDir, sanitizedBase+".ja.lrc")
	if st, err := os.Stat(jaLrc); err == nil && !st.IsDir() {
		if b, err := os.ReadFile(jaLrc); err == nil {
			if strings.TrimSpace(string(b)) != "" {
				res["translationContent"] = string(b)
				res["translationFormat"] = "lrc"
			}
			return res, nil
		}
	}
	jaTxt := filepath.Join(lyricsDir, sanitizedBase+".ja.txt")
	if st, err := os.Stat(jaTxt); err == nil && !st.IsDir() {
		if b, err := os.ReadFile(jaTxt); err == nil {
			if strings.TrimSpace(string(b)) != "" {
				res["translationContent"] = string(b)
				res["translationFormat"] = "txt"
			}
		}
	}
	return res, nil
}

func allowedUserLyricsFileName(name string) bool {
	lower := strings.ToLower(filepath.Base(name))
	if strings.HasSuffix(lower, ".ja.txt") {
		return true
	}
	// Includes standard .lrc and bilingual .ja.lrc (suffix .lrc).
	if strings.HasSuffix(lower, ".lrc") {
		return true
	}
	return false
}

// SaveLrcFile writes a file under the user Lyrics directory. Allowed names: *.lrc, *.ja.lrc, *.ja.txt
func SaveLrcFile(fileName string, content string) error {
	lyricsDir := GetLyricsDir()

	if !allowedUserLyricsFileName(fileName) {
		return fmt.Errorf("file name must end with .lrc, .ja.lrc, or .ja.txt")
	}

	safeName := SanitizeFileName(fileName)
	path := filepath.Join(lyricsDir, safeName)

	return os.WriteFile(path, []byte(content), 0644)
}

// sameFile reports whether two paths name the same file, by absolute path or
// by identity (symlinks, hardlinks) when both exist.
func sameFile(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil && absA == absB {
		return true
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// CopyLyricsFiles imports lyrics files into the Lyrics directory. Only regular
// files whose name ends in .lrc or .txt (case-insensitive, covering .ja.lrc and
// .ja.txt) are copied; anything else is skipped and not counted. The destination
// uses the same sanitised name SaveLrcFile uses. A file with the same name is
// overwritten atomically: the content is written to a temp file in the Lyrics
// directory and renamed over the destination, so a failed copy leaves an existing
// file untouched. A source that is already the destination is counted, not copied.
func CopyLyricsFiles(srcPaths []string) (int, error) {
	lyricsDir := GetLyricsDir()
	count := 0

	for _, srcPath := range srcPaths {
		lower := strings.ToLower(filepath.Base(srcPath))
		if !strings.HasSuffix(lower, ".lrc") && !strings.HasSuffix(lower, ".txt") {
			continue
		}
		info, err := os.Stat(srcPath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		// Store under the same sanitised name SaveLrcFile uses, so a copied
		// file can be found again by FindLyrics.
		fileName := SanitizeFileName(filepath.Base(srcPath))
		destPath := filepath.Join(lyricsDir, fileName)

		if sameFile(srcPath, destPath) {
			// Copying a file onto itself would truncate it before it is read.
			count++
			continue
		}
		if err := copyLyricsFileAtomic(srcPath, destPath); err != nil {
			continue
		}
		count++
	}

	return count, nil
}

func copyLyricsFileAtomic(srcPath, destPath string) error {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	tmpFile, err := os.CreateTemp(filepath.Dir(destPath), ".lyrics-copy-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	success := false
	defer func() {
		if !success {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, srcFile); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	success = true
	return nil
}
