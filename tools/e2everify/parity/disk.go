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
	// NotInLegacy counts disk files with no legacy track: files the library gained after migration.
	NotInLegacy int `json:"notInLegacy"`
	// ContractWithoutLegacyID counts contract tracks with local audio whose id is not a legacy id.
	// The contract exposes no file path, so these cannot be matched to a file; only the counts are compared.
	ContractWithoutLegacyID int `json:"contractLocalWithoutLegacyId"`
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
// track id. A file whose legacy track has local audio in the contract is matched. A file whose legacy
// track does not have local audio is missing from the contract. A file with no legacy track is counted
// as NotInLegacy. Contract tracks with local audio and no legacy id are counted as ContractWithoutLegacyID.
// MissingFirst keeps at most listCap paths of the missing files.
func CompareDiskFiles(files []string, idByPath map[string]string, localByID map[string]bool) DiskFilesSection {
	var sec DiskFilesSection
	sec.OnDisk = len(files)
	for _, local := range localByID {
		if local {
			sec.TracksWithLocalFile++
		}
	}
	legacyIDs := map[string]bool{}
	for _, id := range idByPath {
		legacyIDs[id] = true
	}
	matchedIDs := map[string]bool{}
	for _, f := range files {
		id, ok := idByPath[f]
		switch {
		case !ok:
			sec.NotInLegacy++
		case localByID[id]:
			sec.Matched++
			matchedIDs[id] = true
		default:
			sec.MissingFromContract++
			if len(sec.MissingFirst) < listCap {
				sec.MissingFirst = append(sec.MissingFirst, f)
			}
		}
	}
	for id, local := range localByID {
		if !local {
			continue
		}
		if !legacyIDs[id] {
			sec.ContractWithoutLegacyID++
		} else if !matchedIDs[id] {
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
