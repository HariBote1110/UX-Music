package playlistservice

import (
	"context"
	"reflect"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

func TestRecommendationTracksPaging(t *testing.T) {
	s, _, caller := fixture(t)
	ctx := context.Background()
	recommendations, err := s.ListPlaylistRecommendations(ctx, caller, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	ref := recommendations.Items[0]
	expected, err := s.RecommendationTrackIds(ctx, caller, api.CollectionRef{Kind: "recommendation", Id: &ref.Id, Revision: ref.SelectionVersion})
	if err != nil {
		t.Fatal(err)
	}
	if len(expected) < 2 {
		t.Fatal("fixture requires multiple tracks")
	}
	limit := 1
	request := api.ListPlaylistRecommendationTracksRequest{Path: api.ListPlaylistRecommendationTracksPath{Id: ref.Id}, Query: &api.ListPlaylistRecommendationTracksQuery{Cursor: &ref.TracksPageRef.Cursor, Limit: &limit, SnapshotRevision: &ref.SelectionVersion}}
	actual := []string{}
	for {
		page, err := s.ListPlaylistRecommendationTracks(ctx, caller, request)
		if err != nil {
			t.Fatal(err)
		}
		if page.Revision != ref.SelectionVersion || len(page.Items) != limit {
			t.Fatalf("page=%+v", page)
		}
		for _, track := range page.Items {
			actual = append(actual, track.Id)
		}
		if page.NextCursor == nil {
			break
		}
		request.Query.Cursor = page.NextCursor
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("tracks=%v want %v", actual, expected)
	}
	request.Path.Id = "unknown"
	_, err = s.ListPlaylistRecommendationTracks(ctx, caller, request)
	requireCode(t, err, "not_found")
}
