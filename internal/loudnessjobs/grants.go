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
	"ux-music-sidecar/internal/storage"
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

// walkDirectory lists a folder tree. A variable so that tests can count walks.
var walkDirectory = filepath.WalkDir

// checkGrants verifies at acceptance that each grant resolves to a file or a
// directory. It never walks a directory: the run expands the grants.
func (s *Service) checkGrants(ctx context.Context, c application.Caller, ids []api.GrantId) error {
	if s.options.Grants == nil {
		return apicore.DependencyUnavailable()
	}
	for _, id := range ids {
		_, kind, e := s.options.Grants.ResolveGrant(ctx, c, id)
		if e != nil {
			return publicError(e)
		}
		if kind != "file" && kind != "directory" {
			return apicore.InvalidRequest()
		}
	}
	return nil
}

// expandGrants expands the grants of a normalisation job, in request order. A
// grant that yields no file becomes one failed item, not a rejected request.
// A file reached twice (by two grants, by a folder and a file, or by a grant
// and a library track) is written once: the later occurrence fails with
// invalid_request.
func (r *runner) expandGrants(ctx context.Context) ([]target, error) {
	var out []target
	seen, e := r.trackFiles(ctx)
	if e != nil {
		return nil, e
	}
	add := func(id api.GrantId, path string) {
		key := filepath.Clean(path)
		if real, e := resolvedPath(path); e == nil {
			key = real
		}
		if seen[key] {
			out = append(out, target{grantID: string(id), path: path, err: apicore.InvalidRequest()})
			return
		}
		seen[key] = true
		out = append(out, target{grantID: string(id), path: path})
	}
	for _, id := range r.grants {
		paths, kind, e := r.s.options.Grants.ResolveGrant(ctx, r.caller, id)
		if e != nil {
			out = append(out, target{grantID: string(id), err: publicError(e)})
			continue
		}
		before := len(out)
		for _, p := range paths {
			if kind != "directory" {
				add(id, p)
				continue
			}
			files, e := expandFolder(ctx, p)
			if e != nil {
				return nil, apicore.Cancelled()
			}
			for _, file := range files {
				add(id, file)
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

// trackFiles returns the resolved paths of the library tracks in the job, so
// that a grant naming one of those files is caught. A snapshot failure is
// reported rather than treated as "no track files": without the set, a grant
// naming a track's file would not be caught and the file would be written
// twice.
func (r *runner) trackFiles(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	snap, e := r.s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, publicError(e)
	}
	defer snap.Close()
	for _, t := range r.targets {
		if t.trackID == "" {
			continue
		}
		loc, e := read[api.FileLocator](snap, storage.FileLocators, t.trackID)
		if e != nil {
			continue
		}
		if real, e := resolvedPath(loc.Path); e == nil {
			out[real] = true
		}
	}
	if snap.Err() != nil {
		return nil, apicore.InternalError()
	}
	return out, nil
}

// normalisableExtensions is the set the legacy folder selection accepted.
var normalisableExtensions = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".m4a": true, ".ogg": true}

// expandFolder lists the audio files under root, as the legacy folder selection
// did: recursive, names starting with a dot skipped, sorted by path. It stops
// early, returning the context's error, when the job is cancelled.
func expandFolder(ctx context.Context, root string) ([]string, error) {
	var files []string
	_ = walkDirectory(root, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if path != root && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Only regular files: a symlink or special file with an audio extension
		// would take processing outside the granted tree or block on a device.
		if d.Type().IsRegular() && normalisableExtensions[strings.ToLower(filepath.Ext(name))] {
			files = append(files, path)
		}
		return nil
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sort.Strings(files)
	return files, nil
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
