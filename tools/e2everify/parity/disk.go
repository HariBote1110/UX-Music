package parity

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// scanExtensions are the audio extensions the product's library scan accepts:
// supportedExtensions in internal/scanner/scanner.go.
var scanExtensions = map[string]bool{
	".opus": true,
	".mp3":  true,
	".flac": true,
	".wav":  true,
	".ogg":  true,
	".m4a":  true,
	".mp4":  true,
}

// scanIgnoredPrefix is the file name prefix the product's scan skips (internal/scanner/scanner.go).
const scanIgnoredPrefix = ".ux-metadata-"

// DiskFilesSection compares the audio files under the configured library roots with the contract.
type DiskFilesSection struct {
	Roots                   int      `json:"roots"`
	OnDisk                  int      `json:"filesOnDisk"`
	TracksWithLocalFile     int      `json:"tracksWithLocalFile"`
	Matched                 int      `json:"matched"`
	MissingFromContract     int      `json:"missingFromContract"`
	MissingFirst            []string `json:"missingFromContractFirst"`
	ContractWithoutDiskFile int      `json:"localTracksWithoutDiskFile"`
}

// ScanDisk walks every root and returns the absolute, sorted paths of the audio files the
// product's scan would accept. A root that does not exist contributes nothing, as in the scan.
// It only reads the directory tree; nothing is written.
func ScanDisk(roots []string) ([]string, error) {
	var out []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), scanIgnoredPrefix) {
				return nil
			}
			if scanExtensions[strings.ToLower(filepath.Ext(path))] {
				out = append(out, filepath.Clean(path))
			}
			return nil
		})
	}
	sort.Strings(out)
	return out, nil
}

// CompareDiskFiles matches each disk file to the contract through the legacy library: idByPath maps
// the disk path of a legacy track to its id, and localByID holds the contract's localAudio flag per
// track id. A file is matched when its track is in the contract with local audio; every other file is
// missing from the contract. MissingFirst keeps at most listCap paths.
func CompareDiskFiles(files []string, idByPath map[string]string, localByID map[string]bool) DiskFilesSection {
	var sec DiskFilesSection
	sec.OnDisk = len(files)
	for _, local := range localByID {
		if local {
			sec.TracksWithLocalFile++
		}
	}
	matchedIDs := map[string]bool{}
	for _, f := range files {
		if id, ok := idByPath[f]; ok && localByID[id] {
			sec.Matched++
			matchedIDs[id] = true
			continue
		}
		sec.MissingFromContract++
		if len(sec.MissingFirst) < listCap {
			sec.MissingFirst = append(sec.MissingFirst, f)
		}
	}
	for id, local := range localByID {
		if local && !matchedIDs[id] {
			sec.ContractWithoutDiskFile++
		}
	}
	return sec
}

// statExists reports whether path is an existing directory, for root counting.
func statExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
