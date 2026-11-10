package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "10-library", Run: runLibraryScenario}) }

// runLibraryScenario covers library roots, scanning, adding a track through a rescan,
// the track, album and artist reads, and removing the track again.
func runLibraryScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	base, err := listTrackIDs(ctx, s)
	if err != nil {
		c.expect("library.baseline", false, "", err.Error())
		return c.out
	}
	c.expect("library.baseline-count", len(base.ids) == m.TrackCount,
		fmt.Sprintf("library has the %d fixture tracks before the scenario", m.TrackCount),
		fmt.Sprintf("library has %d tracks, fixture has %d", len(base.ids), m.TrackCount))

	revision, roots, err := libraryRoots(ctx, s)
	if err != nil || len(roots) == 0 {
		c.expect("library.roots", false, "", fmt.Sprintf("no library root to scan (%v)", err))
		return c.out
	}
	grants := make([]string, 0, len(roots))
	for _, r := range roots {
		grants = append(grants, r.grantID)
	}
	// setLibraryRoots writes the current grants back unchanged: a real write with no net effect.
	s.Call(ctx, "setLibraryRoots", invoke.Input{Body: map[string]any{"expectedRevision": revision, "grantIds": grants}})
	_, afterRoots, err := libraryRoots(ctx, s)
	c.expect("library.roots-readback", err == nil && len(afterRoots) == len(roots),
		"library roots read back unchanged after setLibraryRoots",
		fmt.Sprintf("roots after setLibraryRoots: %d, before: %d (%v)", len(afterRoots), len(roots), err))
	// Setting the identical grant list must keep each root id: ids returned before the write stay valid.
	c.expect("library.roots-identity-stable", err == nil && sameRootIDs(roots, afterRoots),
		"setting the identical grant list keeps every root id",
		fmt.Sprintf("root ids before setLibraryRoots %v, after %v (%v)", rootIDsOf(roots), rootIDsOf(afterRoots), err))

	// selectLocalFiles needs a native dialog: called once so the matrix records unavailable.
	s.Call(ctx, "selectLocalFiles", invoke.Input{Body: map[string]any{"kind": "folder", "purpose": "libraryRoot"}})

	if err := scanAndWait(ctx, s, rootIDsOf(roots)); err != nil {
		c.expect("library.rescan", false, "", err.Error())
		return c.out
	}
	rescan, err := listTrackIDs(ctx, s)
	c.expect("library.rescan-no-duplicates", err == nil && len(rescan.ids) == m.TrackCount,
		"rescanning the unchanged folder keeps the track count",
		fmt.Sprintf("track count after rescan: %d (%v), fixture has %d", len(rescan.ids), err, m.TrackCount))

	var pending *extraTrack
	defer func() {
		if pending != nil {
			_ = removeExtraTrack(context.Background(), s, *pending)
		}
	}()
	extra, err := addExtraTrack(ctx, s, m, "library", 880)
	if err != nil {
		c.expect("library.add-extra", false, "", err.Error())
		return c.out
	}
	pending = &extra

	added, err := listTrackIDs(ctx, s)
	c.expect("library.add-extra-count", err == nil && len(added.ids) == m.TrackCount+1,
		"one added file gives one more track after rescan",
		fmt.Sprintf("track count after adding a file: %d (%v), want %d", len(added.ids), err, m.TrackCount+1))

	res := s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": extra.trackID}})
	track := resultOf(res)
	c.expect("library.track-readback", track != nil && str(track, "id") == extra.trackID,
		"getTrack returns the added track",
		fmt.Sprintf("getTrack of the added track did not pass: %s", res.Message))
	if track != nil {
		if albumID := str(track, "albumId"); albumID != "" {
			s.Call(ctx, "getAlbum", invoke.Input{PathParams: map[string]string{"id": albumID}})
			tracksRes := s.Call(ctx, "listAlbumTracks", invoke.Input{PathParams: map[string]string{"id": albumID}})
			albumIDs, _ := itemIDs(tracksRes.Decoded)
			c.expect("library.album-tracks-contain-added", containsID(albumIDs, extra.trackID),
				"listAlbumTracks of the added track's album lists it",
				"listAlbumTracks does not list the added track")
		} else {
			c.expect("library.album-of-added-track", false, "", "added track has no albumId")
		}
		if artists, ok := track["artists"].([]any); ok && len(artists) > 0 {
			if first, ok := artists[0].(map[string]any); ok {
				s.Call(ctx, "getArtist", invoke.Input{PathParams: map[string]string{"id": str(first, "artistId")}})
			}
		}
	}
	s.Call(ctx, "listAlbums", invoke.Input{})
	s.Call(ctx, "listArtists", invoke.Input{})

	if err := removeExtraTrack(ctx, s, extra); err != nil {
		c.expect("library.remove-extra", false, "", err.Error())
		return c.out
	}
	pending = nil
	after, err := listTrackIDs(ctx, s)
	c.expect("library.remove-restores-count", err == nil && len(after.ids) == m.TrackCount,
		"removing the added track restores the fixture track count",
		fmt.Sprintf("track count after removal: %d (%v), want %d", len(after.ids), err, m.TrackCount))
	return c.out
}
