package loudnessjobs

import (
	"context"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// target is one item of a normalisation job: a library track, or a file read
// through a grant. A directory grant yields one target per audio file.
type target struct {
	trackID string // library track; empty for grant items
	grantID string // grant item
	path    string // grant item: the file, or the folder when nothing was found
	err     error  // set when the item fails before any file is touched
}

func (t target) key() string {
	if t.trackID != "" {
		return "track\x00" + t.trackID
	}
	return "file\x00" + t.path
}

func trackTargets(ids []string) []target {
	out := make([]target, 0, len(ids))
	for _, id := range ids {
		out = append(out, target{trackID: id})
	}
	return out
}

// grantTargets expands the grants of a normalisation request. A grant that
// yields no file becomes one failed item, not a rejected request.
func (s *Service) grantTargets(ctx context.Context, c application.Caller, ids []api.GrantId) ([]target, error) {
	if s.options.Grants == nil {
		return nil, apicore.DependencyUnavailable()
	}
	seen := map[api.GrantId]bool{}
	var out []target
	for _, id := range ids {
		if seen[id] {
			return nil, apicore.InvalidRequest()
		}
		seen[id] = true
		paths, kind, e := s.options.Grants.ResolveGrant(ctx, c, id)
		if e != nil {
			return nil, publicError(e)
		}
		before := len(out)
		for _, p := range paths {
			if kind != "directory" {
				out = append(out, target{grantID: string(id), path: p})
				continue
			}
			for _, file := range expandFolder(p) {
				out = append(out, target{grantID: string(id), path: file})
			}
		}
		if len(out) == before {
			failed := target{grantID: string(id), err: apicore.PreconditionFailed()}
			if len(paths) > 0 {
				failed.path = paths[0]
			}
			out = append(out, failed)
		}
	}
	return out, nil
}

// normalisableExtensions is the set the legacy folder selection accepted.
var normalisableExtensions = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".m4a": true, ".ogg": true}

// expandFolder lists the audio files under root, as the legacy folder selection
// did: recursive, names starting with a dot skipped, sorted by path.
func expandFolder(root string) []string {
	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && normalisableExtensions[strings.ToLower(filepath.Ext(name))] {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// grantBase is the common parent folder of every grant file in the job.
func grantBase(targets []target) string {
	var paths []string
	for _, t := range targets {
		if t.grantID != "" && t.err == nil {
			paths = append(paths, t.path)
		}
	}
	return commonParent(paths)
}

// commonParent returns the deepest folder containing every path, compared by
// path components (a port of Mac's NormalizeBasePath.common).
func commonParent(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var shared []string
	for i, p := range paths {
		parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
		folder := []string{}
		if len(parts) > 0 {
			folder = parts[:len(parts)-1]
		}
		if i == 0 {
			shared = folder
			continue
		}
		n := 0
		for n < len(shared) && n < len(folder) && shared[n] == folder[n] {
			n++
		}
		shared = shared[:n]
	}
	return "/" + strings.Join(shared, "/")
}

// clippingSafeGain caps the gain so that the true peak stays at or below 0 dBTP
// (a port of Mac's clippingSafeGain).
func clippingSafeGain(gain, truePeak float64) float64 {
	if truePeak+gain > 0 {
		return gain - (truePeak + gain)
	}
	return gain
}
