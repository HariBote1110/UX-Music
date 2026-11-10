package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "20-playlists", Run: runPlaylistsScenario}) }

// playlistEntry is one item of listPlaylistEntries.
type playlistEntry struct{ entryID, trackID string }

// playlistEntries reads the entries of a playlist in order.
func playlistEntries(ctx context.Context, s *Session, id string) ([]playlistEntry, bool) {
	res := s.Call(ctx, "listPlaylistEntries", invoke.Input{PathParams: map[string]string{"id": id}, Query: map[string][]string{"limit": {maxPageLimit}}})
	page := resultOf(res)
	if page == nil {
		return nil, false
	}
	raw, _ := page["items"].([]any)
	out := make([]playlistEntry, 0, len(raw))
	for _, item := range raw {
		obj, _ := item.(map[string]any)
		out = append(out, playlistEntry{entryID: str(obj, "entryId"), trackID: str(obj, "trackId")})
	}
	return out, true
}

// revisionOf returns the revision of a Playlist, or the accepted revision of a MutationReceipt.
func revisionOf(m map[string]any) string {
	if r := str(m, "revision"); r != "" {
		return r
	}
	return str(m, "acceptedRevision")
}

// runPlaylistsScenario covers create, add, reorder, remove, rename, delete, and the
// playlist recommendation reads. Every write is verified with a read.
func runPlaylistsScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	tracks, err := listTrackIDs(ctx, s)
	if err != nil || len(tracks.ids) < 3 {
		c.expect("playlist.tracks", false, "", fmt.Sprintf("need three fixture tracks (%v)", err))
		return c.out
	}
	picked := tracks.ids[:3]

	created := resultOf(s.Call(ctx, "createPlaylist", invoke.Input{Body: map[string]any{"title": "e2e-playlist"}}))
	if created == nil {
		c.expect("playlist.create", false, "", "createPlaylist did not pass")
		return c.out
	}
	id := str(created, "id")
	rev := revisionOf(created)

	// If a later step fails, the playlist still goes away so the baseline count holds.
	deleted := false
	defer func() {
		if !deleted && id != "" {
			s.Call(context.Background(), "deletePlaylist", invoke.Input{
				PathParams: map[string]string{"id": id},
				Body:       map[string]any{"expectedRevision": rev},
			})
		}
	}()

	added := resultOf(s.Call(ctx, "addPlaylistEntries", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body: map[string]any{
			"expectedRevision": rev,
			"source":           map[string]any{"kind": "inlineTrackIds", "trackIds": picked},
		},
	}))
	if added == nil {
		c.expect("playlist.add-entries", false, "", "addPlaylistEntries did not pass")
		return c.out
	}
	rev = revisionOf(added)
	entries, ok := playlistEntries(ctx, s, id)
	c.expect("playlist.add-entries-readback", ok && len(entries) == 3 && entries[0].trackID == picked[0] && entries[2].trackID == picked[2],
		"addPlaylistEntries adds three entries in the given order",
		fmt.Sprintf("entries after add: %+v", entries))
	if len(entries) != 3 {
		return c.out
	}

	reversed := []string{entries[2].entryID, entries[1].entryID, entries[0].entryID}
	reordered := resultOf(s.Call(ctx, "setPlaylistEntryOrder", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body:       map[string]any{"expectedRevision": rev, "entryIds": reversed},
	}))
	if reordered != nil {
		rev = revisionOf(reordered)
	}
	after, ok := playlistEntries(ctx, s, id)
	c.expect("playlist.reorder-readback", ok && len(after) == 3 && after[0].entryID == reversed[0],
		"setPlaylistEntryOrder puts the reversed order in effect",
		fmt.Sprintf("entry order after reorder: %+v", after))

	if len(after) == 3 {
		victim := after[1]
		removed := s.Call(ctx, "removePlaylistEntry", invoke.Input{
			PathParams: map[string]string{"id": id, "entryId": victim.entryID},
			Body:       map[string]any{"expectedRevision": rev},
		})
		if removed.Outcome == invoke.OutcomePass {
			rev = revisionOf(resultOf(removed))
		}
		left, ok := playlistEntries(ctx, s, id)
		c.expect("playlist.remove-entry-readback", ok && len(left) == 2 && !containsEntry(left, victim.entryID),
			"removePlaylistEntry leaves two entries without the removed one",
			fmt.Sprintf("entries after remove: %+v", left))
	}

	renamed := resultOf(s.Call(ctx, "updatePlaylist", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body:       map[string]any{"expectedRevision": rev, "title": setString("e2e-renamed")},
	}))
	if renamed != nil {
		rev = revisionOf(renamed)
	}
	got := resultOf(s.Call(ctx, "getPlaylist", invoke.Input{PathParams: map[string]string{"id": id}}))
	c.expect("playlist.rename-readback", got != nil && str(got, "title") == "e2e-renamed",
		"updatePlaylist renames the playlist",
		fmt.Sprintf("title after rename: %q", str(got, "title")))

	s.Call(ctx, "listPlaylists", invoke.Input{})
	recs := s.Call(ctx, "listPlaylistRecommendations", invoke.Input{})
	if recIDs, _ := itemIDs(recs.Decoded); len(recIDs) > 0 {
		s.Call(ctx, "listPlaylistRecommendationTracks", invoke.Input{PathParams: map[string]string{"id": recIDs[0]}})
	} else {
		s.setNote("listPlaylistRecommendationTracks", "no recommendation in this run, so no id to read")
	}

	del := s.Call(ctx, "deletePlaylist", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body:       map[string]any{"expectedRevision": rev},
	})
	deleted = del.Outcome == invoke.OutcomePass
	pls, err := listPlaylistIDs(ctx, s)
	c.expect("playlist.delete-readback", err == nil && deleted && !containsID(pls, id) && len(pls) == m.PlaylistCount,
		"deletePlaylist removes the scenario playlist; the baseline playlist remains",
		fmt.Sprintf("playlists after delete: %v (%v), deleted=%v, want %d", pls, err, deleted, m.PlaylistCount))
	return c.out
}

// listPlaylistIDs reads the playlist ids from listPlaylists.
func listPlaylistIDs(ctx context.Context, s *Session) ([]string, error) {
	res := s.Call(ctx, "listPlaylists", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	if res.Outcome != invoke.OutcomePass {
		return nil, fmt.Errorf("listPlaylists did not pass: %s", res.Message)
	}
	ids, _ := itemIDs(res.Decoded)
	return ids, nil
}

func containsEntry(entries []playlistEntry, entryID string) bool {
	for _, e := range entries {
		if e.entryID == entryID {
			return true
		}
	}
	return false
}
