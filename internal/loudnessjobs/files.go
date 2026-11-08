package loudnessjobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func fileHash(path string) (string, int64, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, e
}
func checkDirectory(path string) error {
	if !filepath.IsAbs(path) {
		return apicore.InvalidRequest()
	}
	i, e := os.Stat(path)
	if e != nil {
		return apicore.PreconditionFailed()
	}
	if !i.IsDir() {
		return apicore.InvalidRequest()
	}
	return nil
}
func contained(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func secureDestination(root, relative string) (string, error) {
	root, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	p := filepath.Join(root, relative)
	if !contained(root, p) {
		return "", apicore.PermissionDenied()
	}
	dir := filepath.Dir(p)
	grantRoot, e := os.OpenRoot(root)
	if e != nil {
		return "", e
	}
	defer grantRoot.Close()
	if e = grantRoot.MkdirAll(filepath.Dir(relative), 0700); e != nil {
		return "", apicore.PermissionDenied()
	}
	resolved, e := filepath.EvalSymlinks(dir)
	if e != nil {
		return "", e
	}
	if !contained(root, resolved) {
		return "", apicore.PermissionDenied()
	}
	return filepath.Join(resolved, filepath.Base(p)), nil
}
func extension(p api.DiscEncoding) string {
	switch p.Format {
	case "aac", "alac":
		return ".m4a"
	default:
		return "." + string(p.Format)
	}
}
func hierarchy(snap repository.Snapshot, path string) (string, error) {
	best := ""
	after := ""
	for {
		entries, cursor := snap.List(storage.LibraryRootLocators, repository.ListOptions{After: after, Limit: 200})
		for _, v := range entries {
			loc, e := read[api.FileLocator](snap, storage.LibraryRootLocators, v.ID)
			if e != nil {
				return "", e
			}
			if contained(loc.Path, path) && len(loc.Path) > len(best) {
				best = loc.Path
			}
		}
		if cursor == "" {
			break
		}
		after = cursor
	}
	if snap.Err() != nil {
		return "", apicore.InternalError()
	}
	if best == "" {
		return "", apicore.PreconditionFailed()
	}
	return filepath.Rel(best, path)
}

type prepared struct {
	id, grantID, source, path, originalHash string
	measurement                             *api.LoudnessMeasurement
	gain                                    float64
	err                                     error
	temp, dest, stash, backup, newHash      string
	extension                               string
	size                                    int64
	keepRecovery                            bool
	installed                               bool
	backupMade                              bool
}

// outputExtension is the extension written. Without a profile the source format
// is kept, except that separate mode turns m4a and mp4 into flac (legacy rule).
func (r *runner) outputExtension(source string) string {
	if r.normal.Profile != nil {
		return extension(*r.normal.Profile)
	}
	ext := strings.ToLower(filepath.Ext(source))
	if r.normal.OutputMode == "separate" && (ext == ".m4a" || ext == ".mp4") {
		return ".flac"
	}
	return ext
}

// lossless reports whether the output keeps every sample.
func lossless(profile *api.DiscEncoding, extension string) bool {
	if profile != nil {
		return profile.Format == "flac" || profile.Format == "wav" || profile.Format == "alac"
	}
	return extension == ".flac" || extension == ".wav"
}

func (r *runner) prepare(ctx context.Context, snap repository.Snapshot, t target) (p prepared) {
	p.id, p.grantID = t.trackID, t.grantID
	if t.err != nil {
		p.source, p.err = t.path, t.err
		return
	}
	var tr api.Track
	var loc api.FileLocator
	var e error
	source := t.path
	if t.grantID == "" {
		tr, e = read[api.Track](snap, storage.Tracks, t.trackID)
		if e != nil {
			p.err = e
			return
		}
		loc, e = read[api.FileLocator](snap, storage.FileLocators, t.trackID)
		if e != nil {
			p.err = e
			return
		}
		source = loc.Path
	}
	p.source = source
	if !filepath.IsAbs(source) {
		p.err = apicore.PreconditionFailed()
		return
	}
	p.path, e = filepath.EvalSymlinks(source)
	if e != nil {
		p.err = apicore.PreconditionFailed()
		return
	}
	p.originalHash, _, e = fileHash(p.path)
	if e != nil {
		p.err = apicore.PreconditionFailed()
		return
	}
	metric := r.metric
	if r.normal != nil && r.normal.TargetMetric != nil {
		metric = string(*r.normal.TargetMetric)
	}
	var measured float64
	found := false
	if tr.Loudness != nil {
		for _, m := range *tr.Loudness {
			if string(m.Metric) == metric && m.AssetHash == p.originalHash && finite(m.Value) {
				measured = m.Value
				found = true
				break
			}
		}
	}
	if r.normal == nil || r.normal.ExplicitGainDb == nil {
		if r.normal == nil || !found {
			measured, e = r.s.options.Analyser.Measure(ctx, p.path, api.LoudnessMeasurementMetric(metric))
			if e != nil {
				p.err = publicError(e)
				return
			}
			if !finite(measured) {
				p.err = apicore.PreconditionFailed()
				return
			}
		}
	}
	if r.normal == nil {
		p.measurement = &api.LoudnessMeasurement{TrackId: t.trackID, Metric: api.LoudnessMeasurementMetric(metric), Value: measured, AlgorithmVersion: "loudnessjobs-v1", AssetHash: p.originalHash}
		return
	}
	n := r.normal
	if n.ExplicitGainDb != nil {
		p.gain = *n.ExplicitGainDb
	} else {
		g := playback.NormalisationGainDb(&api.PlaybackProcessing{Normalisation: true, TargetLufs: *n.TargetValue}, measured, true)
		if g == nil {
			p.err = apicore.PreconditionFailed()
			return
		}
		p.gain = *g
	}
	p.extension = r.outputExtension(source)
	if n.PreventClipping != nil && *n.PreventClipping && lossless(n.Profile, p.extension) {
		truePeak, e := r.s.options.Analyser.Measure(ctx, p.path, "truePeakDbtp")
		if e != nil {
			p.err = publicError(e)
			return
		}
		if !finite(truePeak) {
			p.err = apicore.PreconditionFailed()
			return
		}
		p.gain = clippingSafeGain(p.gain, truePeak)
	}
	p.dest = p.path
	if n.OutputMode == "separate" {
		relative := filepath.Base(p.path)
		if p.grantID != "" {
			relative = filepath.Base(source)
		}
		if n.PreserveRelativeHierarchy {
			if p.grantID == "" {
				relative, e = hierarchy(snap, loc.Path)
			} else {
				relative, e = filepath.Rel(r.base, source)
			}
			if e != nil {
				p.err = e
				return
			}
		}
		relative = strings.TrimSuffix(relative, filepath.Ext(relative)) + p.extension
		p.dest, e = secureDestination(r.output, relative)
		if e != nil {
			p.err = publicError(e)
			return
		}
		if p.dest == p.path {
			p.err = apicore.PreconditionFailed()
			return
		}
		if _, e = os.Lstat(p.dest); !os.IsNotExist(e) {
			p.err = apicore.PreconditionFailed()
			return
		}
	}
	f, e := os.CreateTemp(filepath.Dir(p.dest), ".loudness-*"+p.extension)
	if e != nil {
		p.err = publicError(e)
		return
	}
	p.temp = f.Name()
	if e = f.Close(); e != nil {
		p.err = publicError(e)
		return
	}
	if n.Profile != nil {
		e = r.s.options.Encoder.Encode(ctx, p.path, p.temp, p.gain, *n.Profile)
	} else if kept, ok := r.s.options.Encoder.(KeptFormatEncoder); ok {
		e = kept.EncodeKeptFormat(ctx, p.path, p.temp, p.gain, p.extension)
	} else {
		e = apicore.DependencyUnavailable()
	}
	if e != nil {
		p.err = publicError(e)
		return
	}
	if e = syncFile(p.temp); e != nil {
		p.err = publicError(e)
		return
	}
	p.newHash, p.size, e = fileHash(p.temp)
	if e != nil {
		p.err = publicError(e)
		return
	}
	if n.OutputMode == "overwrite" {
		info, e := os.Stat(p.path)
		if e != nil {
			p.err = publicError(e)
			return
		}
		if e = os.Chmod(p.temp, info.Mode().Perm()); e != nil {
			p.err = publicError(e)
			return
		}
		f, e := os.CreateTemp(filepath.Dir(p.path), ".loudness-restore-*")
		if e != nil {
			p.err = publicError(e)
			return
		}
		p.stash = f.Name()
		f.Close()
		os.Remove(p.stash)
		if e = os.Link(p.path, p.stash); e != nil {
			p.err = publicError(e)
			return
		}
		if n.Backup {
			p.backup = p.path + ".bak"
			if _, e = os.Lstat(p.backup); !os.IsNotExist(e) {
				p.err = apicore.PreconditionFailed()
				return
			}
		}
	}
	return
}
func (p *prepared) install() error {
	if p.err != nil || p.temp == "" {
		return nil
	}
	current, _, e := fileHash(p.path)
	if e != nil || current != p.originalHash {
		return apicore.PreconditionFailed()
	}
	if p.backup != "" {
		if e = os.Link(p.stash, p.backup); e != nil {
			return e
		}
		p.backupMade = true
	}
	if p.stash != "" {
		e = os.Rename(p.temp, p.dest)
	} else {
		e = os.Link(p.temp, p.dest)
	}
	if e != nil {
		if p.backupMade {
			os.Remove(p.backup)
			p.backupMade = false
		}
		return e
	}
	p.installed = true
	return nil
}
func (p *prepared) rollback() error {
	var errs []error
	if p.installed {
		if p.stash != "" {
			if e := os.Rename(p.dest, p.temp); e != nil {
				errs = append(errs, e)
			}
			if e := os.Rename(p.stash, p.dest); e != nil {
				errs = append(errs, e)
			}
		} else {
			if e := os.Remove(p.dest); e != nil {
				errs = append(errs, e)
			}
		}
		p.installed = false
	}
	if p.backupMade {
		if e := os.Remove(p.backup); e != nil {
			errs = append(errs, e)
		}
		p.backupMade = false
	}
	if len(errs) > 0 {
		p.keepRecovery = true
	}
	return errors.Join(errs...)
}
func (p *prepared) cleanup() {
	if p.keepRecovery {
		return
	}
	if p.temp != "" {
		os.Remove(p.temp)
	}
	if p.stash != "" {
		os.Remove(p.stash)
	}
}
func restoreLink(path, stash string) error {
	if _, e := os.Lstat(stash); e == nil {
		return nil
	}
	return os.Link(path, stash)
}
func resolvedPath(path string) (string, error) { return filepath.EvalSymlinks(path) }

func syncFile(path string) error {
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		return e
	}
	err := f.Sync()
	return errors.Join(err, f.Close())
}
