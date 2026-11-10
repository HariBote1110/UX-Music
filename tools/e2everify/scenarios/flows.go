package scenarios

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

// extraPrefix names every file a scenario adds to the music folder, so a leftover can be spotted.
const extraPrefix = "e2e-extra-"

// checks collects the assertions of one scenario.
type checks struct{ out []matrix.Assertion }

// expect records one assertion: okMsg when cond holds, badMsg otherwise.
func (c *checks) expect(name string, cond bool, okMsg, badMsg string) {
	msg := okMsg
	if !cond {
		msg = badMsg
	}
	c.out = append(c.out, matrix.Assertion{Name: name, Pass: cond, Message: msg})
}

// trackPage is the id list and library revision of one listTracks page.
type trackPage struct {
	ids      []string
	revision string
}

// listTrackIDs reads every track id (one page, limit 200) and the library revision.
func listTrackIDs(ctx context.Context, s *Session) (trackPage, error) {
	res := s.Call(ctx, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	page := resultOf(res)
	if page == nil {
		return trackPage{}, fmt.Errorf("listTracks did not pass: %s", res.Message)
	}
	ids, _ := itemIDs(res.Decoded)
	return trackPage{ids: ids, revision: str(page, "revision")}, nil
}

// baselineTrackID returns the id of the first baseline fixture track when it is in the library.
// Scenarios use it instead of the list's first item, whose order can change after an add.
func baselineTrackID(page trackPage) (string, bool) {
	want := fixture.Definition().Tracks[0].ID
	return want, containsID(page.ids, want)
}

// libraryRoot is one entry of getLibraryRoots.
type libraryRoot struct{ rootID, grantID string }

// libraryRoots returns the library revision and the roots, read with getLibraryRoots.
func libraryRoots(ctx context.Context, s *Session) (string, []libraryRoot, error) {
	res := s.Call(ctx, "getLibraryRoots", invoke.Input{})
	r := resultOf(res)
	if r == nil {
		return "", nil, fmt.Errorf("getLibraryRoots did not pass: %s", res.Message)
	}
	raw, _ := r["roots"].([]any)
	var roots []libraryRoot
	for _, item := range raw {
		obj, _ := item.(map[string]any)
		roots = append(roots, libraryRoot{rootID: str(obj, "rootId"), grantID: str(obj, "grantId")})
	}
	return str(r, "revision"), roots, nil
}

// startJob returns the job id from a 202 Job response, or an error when the call did not pass.
func startJob(res invoke.Result, what string) (string, error) {
	job := resultOf(res)
	if job == nil {
		return "", fmt.Errorf("%s did not start a job: %s", what, res.Message)
	}
	id := str(job, "jobId")
	if id == "" {
		return "", fmt.Errorf("%s returned no jobId", what)
	}
	return id, nil
}

// finishJob waits for a job and returns an error unless it succeeded.
func finishJob(ctx context.Context, s *Session, jobID, what string) error {
	job, err := awaitJob(ctx, s, jobID)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if status := str(job, "status"); status != "succeeded" {
		return fmt.Errorf("%s ended with status %q", what, status)
	}
	return nil
}

// scanAndWait runs scanLibrary over the given roots and waits for it to succeed.
func scanAndWait(ctx context.Context, s *Session, rootIDs []string) error {
	res := s.Call(ctx, "scanLibrary", invoke.Input{Body: map[string]any{"rootIds": rootIDs}})
	id, err := startJob(res, "scanLibrary")
	if err != nil {
		return err
	}
	return finishJob(ctx, s, id, "scanLibrary")
}

// rootIDsOf returns the root ids and the grant ids of the current roots.
func rootIDsOf(roots []libraryRoot) []string {
	ids := make([]string, 0, len(roots))
	for _, r := range roots {
		ids = append(ids, r.rootID)
	}
	return ids
}

// sameRootIDs reports whether both lists hold the same root ids, regardless of order.
func sameRootIDs(a, b []libraryRoot) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, r := range a {
		seen[r.rootID]++
	}
	for _, r := range b {
		if seen[r.rootID] == 0 {
			return false
		}
		seen[r.rootID]--
	}
	return true
}

// extraTrack is a WAV file a scenario added to the music folder and scanned in.
type extraTrack struct {
	path    string
	trackID string
}

// addExtraTrack writes one tone file into the music folder, rescans, and returns the new track id.
// It fails unless exactly one new track appears.
func addExtraTrack(ctx context.Context, s *Session, m fixture.Manifest, stem string, freq float64) (extraTrack, error) {
	before, err := listTrackIDs(ctx, s)
	if err != nil {
		return extraTrack{}, err
	}
	path := filepath.Join(m.MusicDir, extraPrefix+stem+".wav")
	if err := fixture.WriteTone(path, freq); err != nil {
		return extraTrack{}, fmt.Errorf("write extra track: %w", err)
	}
	_, roots, err := libraryRoots(ctx, s)
	if err != nil {
		os.Remove(path)
		return extraTrack{}, err
	}
	if err := scanAndWait(ctx, s, rootIDsOf(roots)); err != nil {
		os.Remove(path)
		return extraTrack{}, err
	}
	after, err := listTrackIDs(ctx, s)
	if err != nil {
		os.Remove(path)
		return extraTrack{}, err
	}
	added := diffIDs(before.ids, after.ids)
	if len(added) != 1 {
		os.Remove(path)
		return extraTrack{}, fmt.Errorf("expected one new track after rescan, found %d", len(added))
	}
	return extraTrack{path: path, trackID: added[0]}, nil
}

// removeExtraTrack removes a track's membership from the library and deletes its file.
// The library keeps no copy of the file, so a later rescan does not bring it back.
func removeExtraTrack(ctx context.Context, s *Session, t extraTrack) error {
	page, err := listTrackIDs(ctx, s)
	if err != nil {
		return err
	}
	res := s.Call(ctx, "deleteTracks", invoke.Input{Body: map[string]any{
		"expectedRevision": page.revision,
		"trackIds":         []string{t.trackID},
		"mode":             "removeMembership",
	}})
	id, err := startJob(res, "deleteTracks")
	if err != nil {
		return err
	}
	if err := finishJob(ctx, s, id, "deleteTracks"); err != nil {
		return err
	}
	return os.Remove(t.path)
}

// diffIDs returns the ids of after that are not in before, in after's order.
func diffIDs(before, after []string) []string {
	seen := make(map[string]bool, len(before))
	for _, id := range before {
		seen[id] = true
	}
	var out []string
	for _, id := range after {
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out
}

// containsID reports whether ids holds id.
func containsID(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
