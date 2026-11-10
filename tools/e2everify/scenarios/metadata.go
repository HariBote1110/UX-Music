package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "40-metadata", Run: runMetadataScenario}) }

// runMetadataScenario edits the metadata of an extra track (never a baseline one),
// reloads its tags, and sets and restores album artwork and track order on a baseline album.
func runMetadataScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	extra, err := addExtraTrack(ctx, s, m, "metadata", 660)
	if err != nil {
		c.expect("metadata.add-extra", false, "", err.Error())
		return c.out
	}
	var pending *extraTrack = &extra
	defer func() {
		if pending != nil {
			_ = removeExtraTrack(context.Background(), s, *pending)
		}
	}()

	s.Call(ctx, "getTrackMetadata", invoke.Input{Body: map[string]any{"trackIds": []string{extra.trackID}}})

	page, err := listTrackIDs(ctx, s)
	if err != nil {
		c.expect("metadata.library-revision", false, "", err.Error())
		return c.out
	}
	started := s.Call(ctx, "updateTrackMetadata", invoke.Input{Body: map[string]any{
		"expectedRevision": page.revision,
		"trackIds":         []string{extra.trackID},
		"patch": map[string]any{
			"title":       setString("E2E Title"),
			"artistText":  setString("E2E Artist"),
			"albumTitle":  setString("E2E Album"),
			"releaseDate": map[string]any{"kind": "set", "value": map[string]any{"precision": "year", "year": 2001}},
		},
		"writeTags": false,
	}})
	if id, err := startJob(started, "updateTrackMetadata"); err != nil {
		c.expect("metadata.update", false, "", err.Error())
	} else if err := finishJob(ctx, s, id, "updateTrackMetadata"); err != nil {
		c.expect("metadata.update", false, "", err.Error())
	} else {
		track := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": extra.trackID}}))
		c.expect("metadata.update-readback", track != nil && str(track, "title") == "E2E Title",
			"updateTrackMetadata changes the title, read back with getTrack",
			fmt.Sprintf("title after update: %q", str(track, "title")))
		md := resultOf(s.Call(ctx, "getTrackMetadata", invoke.Input{Body: map[string]any{"trackIds": []string{extra.trackID}}}))
		c.expect("metadata.query-readback", md != nil,
			"getTrackMetadata answers after the update",
			"getTrackMetadata did not pass after the update")
	}

	reload := s.Call(ctx, "reloadTrackTags", invoke.Input{Body: map[string]any{"trackIds": []string{extra.trackID}}})
	if id, err := startJob(reload, "reloadTrackTags"); err != nil {
		c.expect("metadata.reload-tags", false, "", err.Error())
	} else {
		err := finishJob(ctx, s, id, "reloadTrackTags")
		c.expect("metadata.reload-tags", err == nil, "reloadTrackTags finished", fmt.Sprint(err))
	}

	setAlbumArtworkAndOrder(ctx, s, &c)

	if err := removeExtraTrack(ctx, s, extra); err != nil {
		c.expect("metadata.remove-extra", false, "", err.Error())
		return c.out
	}
	pending = nil
	return c.out
}

// setAlbumArtworkAndOrder works on the first baseline album. It sets the artwork to its
// current value (no net change) and reverses and restores the track order.
func setAlbumArtworkAndOrder(ctx context.Context, s *Session, c *checks) {
	tracks, err := listTrackIDs(ctx, s)
	baseID, found := baselineTrackID(tracks)
	if err != nil || !found {
		c.expect("album.baseline", false, "", fmt.Sprintf("baseline fixture track missing (%v)", err))
		return
	}
	track := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": baseID}}))
	albumID := str(track, "albumId")
	if albumID == "" {
		c.expect("album.baseline", false, "", "baseline track has no albumId")
		return
	}
	album := resultOf(s.Call(ctx, "getAlbum", invoke.Input{PathParams: map[string]string{"id": albumID}}))
	if album == nil {
		c.expect("album.baseline", false, "", "getAlbum of the baseline album did not pass")
		return
	}

	if artwork := str(album, "artworkId"); artwork == "" {
		s.setNote("setAlbumArtwork", "the baseline album has no artwork id, so there is no value to set back")
	} else {
		started := s.Call(ctx, "setAlbumArtwork", invoke.Input{
			PathParams: map[string]string{"id": albumID},
			Body:       map[string]any{"expectedRevision": str(album, "revision"), "artworkId": setString(artwork)},
		})
		if id, err := startJob(started, "setAlbumArtwork"); err == nil {
			err = finishJob(ctx, s, id, "setAlbumArtwork")
			c.expect("album.artwork-readback", err == nil && str(resultOf(s.Call(ctx, "getAlbum", invoke.Input{PathParams: map[string]string{"id": albumID}})), "artworkId") == artwork,
				"setAlbumArtwork keeps the artwork id",
				fmt.Sprintf("artwork job: %v", err))
		} else {
			c.expect("album.artwork", false, "", err.Error())
		}
	}

	order := stringList(album["trackOrder"])
	if len(order) < 2 {
		s.setNote("setAlbumTrackOrder", "the baseline album has fewer than two tracks, so no order change is observable")
		return
	}
	reversed := make([]string, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		reversed = append(reversed, order[i])
	}
	changed := resultOf(s.Call(ctx, "setAlbumTrackOrder", invoke.Input{
		PathParams: map[string]string{"id": albumID},
		Body:       map[string]any{"expectedRevision": str(album, "revision"), "trackIds": reversed},
	}))
	if changed == nil {
		c.expect("album.track-order", false, "", "setAlbumTrackOrder did not pass")
		return
	}
	readBack := resultOf(s.Call(ctx, "getAlbum", invoke.Input{PathParams: map[string]string{"id": albumID}}))
	c.expect("album.track-order-readback", readBack != nil && equalStrings(stringList(readBack["trackOrder"]), reversed),
		"setAlbumTrackOrder applies the reversed order",
		fmt.Sprintf("track order after set: %v", stringList(readBack["trackOrder"])))

	s.Call(ctx, "setAlbumTrackOrder", invoke.Input{
		PathParams: map[string]string{"id": albumID},
		Body:       map[string]any{"expectedRevision": revisionOf(changed), "trackIds": order},
	})
}

// stringList converts a decoded JSON array of strings.
func stringList(v any) []string {
	raw, _ := v.([]any)
	out := make([]string, 0, len(raw))
	for _, x := range raw {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
