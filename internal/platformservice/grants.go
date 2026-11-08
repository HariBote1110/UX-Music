package platformservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type grant struct {
	dto               api.FileGrant
	paths             []string
	ownerKind         apicore.PrincipalKind
	ownerDevice       string
	selectedDirectory bool
}

func (s *Service) ResolveGrant(ctx context.Context, c application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error) {
	if e := ctx.Err(); e != nil {
		return nil, "", failure(e)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[id]
	if !ok || g.ownerKind != c.Principal.Kind || g.ownerDevice != c.Principal.DeviceID {
		return nil, "", apicore.NotFound()
	}
	if !s.options.Clock().Before(g.dto.ExpiresAt) {
		return nil, "", apicore.PreconditionFailed()
	}
	return append([]string{}, g.paths...), g.dto.Kind, nil
}

// ContainsPath checks live grants after lexical and symlink containment checks.
// It is a containment helper; consumers must first call ResolveGrant for ownership.
func (s *Service) ContainsPath(id api.GrantId, path string) bool {
	s.mu.Lock()
	g, ok := s.grants[id]
	live := ok && s.options.Clock().Before(g.dto.ExpiresAt)
	s.mu.Unlock()
	if !live || !filepath.IsAbs(path) {
		return false
	}
	path = filepath.Clean(path)
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil {
		return false
	}
	for _, root := range g.paths {
		canonical, e := filepath.EvalSymlinks(root)
		if e != nil {
			continue
		}
		if g.dto.Kind == "file" {
			if path == root && resolved == canonical {
				return true
			}
			continue
		}
		if within(root, path) && within(canonical, resolved) {
			return true
		}
	}
	return false
}
func within(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func cancelledSelection() api.FileSelection {
	return api.FileSelection{Status: "cancelled", Grants: []api.FileGrant{}}
}
func (s *Service) SelectLocalFiles(ctx context.Context, c application.Caller, r api.SelectLocalFilesRequest) (api.FileSelection, error) {
	var zero api.FileSelection
	if e := local(c); e != nil {
		return zero, e
	}
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if e := ctx.Err(); e != nil {
		return zero, failure(e)
	}
	switch r.Body.Kind {
	case "file", "files", "folder":
	default:
		return zero, apicore.InvalidRequest()
	}
	switch r.Body.Purpose {
	case "import", "export", "libraryRoot", "artwork", "lyrics":
	default:
		return zero, apicore.InvalidRequest()
	}
	timeout := 5 * time.Minute
	if r.Body.TimeoutMilliseconds != nil {
		n := *r.Body.TimeoutMilliseconds
		if n < 1 || n > 900000 {
			return zero, apicore.InvalidRequest()
		}
		if d := time.Duration(n) * time.Millisecond; d < timeout {
			timeout = d
		}
	}
	// Copy filters before dispatching work beyond this call's lifetime.
	if r.Body.Filters != nil {
		filters := append([]string{}, (*r.Body.Filters)...)
		r.Body.Filters = &filters
	}
	key, hash := requestKey(c, "selectLocalFiles"), digest(r)
	s.mu.Lock()
	if old, ok := s.selections[key]; ok {
		s.mu.Unlock()
		if old.Hash != hash {
			return zero, apicore.PreconditionFailed()
		}
		return cloneSelection(old.Result), nil
	}
	if s.shutdownDone != nil {
		s.mu.Unlock()
		return zero, apicore.PreconditionFailed()
	}
	if s.options.Headless || s.options.Dialogs == nil {
		s.mu.Unlock()
		return zero, apicore.CapabilityUnavailable()
	}
	if s.dialogOpen {
		s.mu.Unlock()
		return zero, apicore.ResourceBusy()
	}
	s.dialogOpen = true
	dialogCtx, cancel := context.WithTimeout(ctx, timeout)
	s.dialogCancel = cancel
	s.mu.Unlock()
	// Keep the gate until both the presenter and this interaction have finished.
	// A presenter ignoring cancellation must not allow a second native panel.
	presenterDone, callerDone := false, false
	release := func(presenter bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if presenter {
			presenterDone = true
		} else {
			callerDone = true
		}
		if presenterDone && callerDone {
			s.dialogOpen = false
			s.dialogCancel = nil
		}
	}
	defer release(false)
	defer cancel()
	type answer struct {
		paths []string
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		paths, e := s.options.Dialogs.Select(withDialogRequestID(dialogCtx, c.RequestID), r.Body)
		paths = append([]string{}, paths...)
		release(true)
		answers <- answer{paths, e}
	}()
	var a answer
	select {
	case a = <-answers:
	case <-dialogCtx.Done():
		a.err = dialogCtx.Err()
	}
	if dialogCtx.Err() != nil {
		a.err = dialogCtx.Err()
	}
	if a.err != nil && !errors.Is(a.err, context.Canceled) && !errors.Is(a.err, context.DeadlineExceeded) {
		return zero, failure(a.err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownDone != nil {
		return zero, apicore.PreconditionFailed()
	}
	// Only completed interactions are replayable; errors never create a grant.
	out := cancelledSelection()
	if errors.Is(a.err, context.DeadlineExceeded) {
		out.Status = "timedOut"
	}
	if a.err == nil && len(a.paths) > 0 {
		if r.Body.Kind != "files" && len(a.paths) != 1 {
			return zero, apicore.InvalidRequest()
		}
		kind := api.FileGrantKind("file")
		if r.Body.Kind == "folder" {
			kind = "directory"
		}
		kinds := make([]api.FileGrantKind, len(a.paths))
		for i := range kinds {
			kinds[i] = kind
		}
		pending, grants, e := s.newGrants(c, a.paths, kinds, s.options.Clock().Add(12*time.Hour))
		if e != nil {
			return zero, e
		}
		for id, g := range pending {
			s.grants[id] = g
		}
		out = api.FileSelection{Status: "selected", Grants: grants}
	}
	s.selections[key] = selectionReceipt{hash, cloneSelection(out)}
	return out, nil
}

// newGrants builds grants for host paths without registering them. Callers hold mu and
// register the result only after every path is valid, so a rejected request mints nothing.
func (s *Service) newGrants(c application.Caller, paths []string, kinds []api.FileGrantKind, expires time.Time) (map[api.GrantId]grant, []api.FileGrant, error) {
	pending := make(map[api.GrantId]grant, len(paths))
	out := make([]api.FileGrant, 0, len(paths))
	for i, path := range paths {
		// Presenters answer with absolute host paths; relative paths are never resolved against the process directory.
		if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
			return nil, nil, apicore.InvalidRequest()
		}
		absolute := filepath.Clean(path)
		id, e := s.randomID("grant_")
		if e != nil {
			return nil, nil, e
		}
		if _, ok := s.grants[id]; ok {
			return nil, nil, apicore.InternalError()
		}
		if _, ok := pending[id]; ok {
			return nil, nil, apicore.InternalError()
		}
		kind := kinds[i]
		dto := api.FileGrant{GrantId: id, DisplayName: filepath.Base(absolute), Kind: kind, ExpiresAt: expires}
		pending[id] = grant{dto, []string{absolute}, c.Principal.Kind, c.Principal.DeviceID, kind == "directory"}
		out = append(out, dto)
	}
	return pending, out, nil
}

// GrantDroppedFiles mints grants for paths a GUI host reports from a drag and drop.
// Validation is all-or-nothing, and the grants match dialog grants: same expiry and replay receipts.
func (s *Service) GrantDroppedFiles(ctx context.Context, c application.Caller, r api.GrantDroppedFilesRequest) (api.FileSelection, error) {
	var zero api.FileSelection
	if e := local(c); e != nil {
		return zero, e
	}
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if e := ctx.Err(); e != nil {
		return zero, failure(e)
	}
	paths := append([]string{}, r.Body.Paths...)
	if len(paths) < 1 || len(paths) > 200 {
		return zero, apicore.InvalidRequest()
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
			return zero, apicore.InvalidRequest()
		}
		clean := filepath.Clean(path)
		if seen[clean] {
			return zero, apicore.InvalidRequest()
		}
		seen[clean] = true
	}
	key, hash := requestKey(c, "grantDroppedFiles"), digest(r)
	s.mu.Lock()
	if old, ok := s.selections[key]; ok {
		s.mu.Unlock()
		if old.Hash != hash {
			return zero, apicore.PreconditionFailed()
		}
		return cloneSelection(old.Result), nil
	}
	if s.shutdownDone != nil {
		s.mu.Unlock()
		return zero, apicore.PreconditionFailed()
	}
	s.mu.Unlock()
	// A dropped path must exist when it is granted. Stat outside mu; symlinks are followed,
	// as the stored path is the one the host reported, exactly as for dialog answers.
	kinds := make([]api.FileGrantKind, len(paths))
	for i, path := range paths {
		info, e := os.Stat(path)
		if e != nil {
			return zero, apicore.PreconditionFailed()
		}
		kinds[i] = "file"
		if info.IsDir() {
			kinds[i] = "directory"
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Another request with the same ID may have completed while the paths were checked.
	if old, ok := s.selections[key]; ok {
		if old.Hash != hash {
			return zero, apicore.PreconditionFailed()
		}
		return cloneSelection(old.Result), nil
	}
	if s.shutdownDone != nil {
		return zero, apicore.PreconditionFailed()
	}
	pending, grants, e := s.newGrants(c, paths, kinds, s.options.Clock().Add(12*time.Hour))
	if e != nil {
		return zero, e
	}
	for id, g := range pending {
		s.grants[id] = g
	}
	out := api.FileSelection{Status: "selected", Grants: grants}
	s.selections[key] = selectionReceipt{hash, cloneSelection(out)}
	return out, nil
}

// IssueGrant issues local grants for internal outputs under configured platform roots.
func (s *Service) IssueGrant(ctx context.Context, kind api.FileGrantKind, path string) (api.FileGrant, error) {
	var zero api.FileGrant
	if e := ctx.Err(); e != nil {
		return zero, failure(e)
	}
	if kind != "file" && kind != "directory" {
		return zero, apicore.InvalidRequest()
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return zero, apicore.PermissionDenied()
	}
	path = filepath.Clean(path)
	resolved, e := resolveOutputPath(path)
	if e != nil {
		return zero, apicore.PermissionDenied()
	}
	roots := append(append([]string{}, s.options.LibraryRoots...), s.options.AppDataDirs...)
	if s.options.RootsProvider != nil {
		current, err := s.options.RootsProvider(ctx)
		if err != nil {
			return zero, failure(err)
		}
		roots = append(roots, current...)
	}
	s.mu.Lock()
	for _, g := range s.grants {
		if g.selectedDirectory && g.dto.Kind == "directory" && g.ownerKind == apicore.Local && g.ownerDevice == "" && s.options.Clock().Before(g.dto.ExpiresAt) {
			roots = append(roots, g.paths...)
		}
	}
	s.mu.Unlock()
	allowed := false
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			continue
		}
		canonical, e := filepath.EvalSymlinks(root)
		// Internal producers may already have canonicalised the selected directory.
		lexical := within(filepath.Clean(root), path) || path == resolved
		if e == nil && lexical && within(canonical, resolved) {
			allowed = true
			break
		}
	}
	if !allowed {
		return zero, apicore.PermissionDenied()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownDone != nil {
		return zero, apicore.PreconditionFailed()
	}
	id, e := s.randomID("grant_")
	if e != nil {
		return zero, e
	}
	if _, ok := s.grants[id]; ok {
		return zero, apicore.InternalError()
	}
	dto := api.FileGrant{GrantId: id, Kind: kind, DisplayName: filepath.Base(path), ExpiresAt: s.options.Clock().Add(12 * time.Hour)}
	s.grants[id] = grant{dto, []string{path}, apicore.Local, "", false}
	return dto, nil
}

// Resolve the nearest existing ancestor so new output paths also retain symlink boundaries.
func resolveOutputPath(path string) (string, error) {
	resolved, e := filepath.EvalSymlinks(path)
	if e == nil {
		return resolved, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	// A dangling symlink must not be treated as a new output directory.
	if _, statErr := os.Lstat(path); statErr == nil {
		return "", e
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", e
	}
	resolved, e = resolveOutputPath(parent)
	if e != nil {
		return "", e
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}
