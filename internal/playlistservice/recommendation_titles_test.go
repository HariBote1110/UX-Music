package playlistservice

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func recommendationByID(t *testing.T, page api.PlaylistRecommendationPage, id string) api.PlaylistRecommendation {
	t.Helper()
	for _, rec := range page.Items {
		if rec.Id == id {
			return rec
		}
	}
	t.Fatalf("recommendation %q missing from %+v", id, page.Items)
	return api.PlaylistRecommendation{}
}

func requireRecommendationText(t *testing.T, rec api.PlaylistRecommendation, title, description string) {
	t.Helper()
	if rec.Title != title || rec.Description == nil || *rec.Description != description {
		t.Fatalf("%s: title=%q description=%v, want %q / %q", rec.Id, rec.Title, rec.Description, title, description)
	}
}

func TestRecommendationTitlesUseLegacyTexts(t *testing.T) {
	s, _, c := fixture(t)
	page, err := s.ListPlaylistRecommendations(context.Background(), c, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// The fixture has play counts and no selection scores, so these buckets appear.
	requireRecommendationText(t, recommendationByID(t, page, "recently_added"), "最近追加した曲", "最近ライブラリに追加した曲")
	requireRecommendationText(t, recommendationByID(t, page, "most_played"), "よく聴く曲", "再生回数が多い曲")
	requireRecommendationText(t, recommendationByID(t, page, "random_pick"), "ランダムピック", "ライブラリからランダムに選んだ曲")
	requireRecommendationText(t, recommendationByID(t, page, "rediscover"), "聴き返したい曲", "しばらく再生していない、よく聴いていた曲")
	requireRecommendationText(t, recommendationByID(t, page, "artist_spotlight"), "Artist の特集", "よく聴いているアーティストの特集")
	requireRecommendationText(t, recommendationByID(t, page, "album_deep_cut"), "アルバムの隠れた名曲", "よく聴くアルバムの中で、まだあまり再生していない曲")
	requireRecommendationText(t, recommendationByID(t, page, "genre_mix"), "Rock ミックス", "「Rock」ジャンルの曲を集めたミックス")
}

func TestRecommendationAnalysedTitle(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	raw, _ := json.Marshal(api.SelectionStatistic{AlgorithmVersion: "1", Score: 0.5})
	if _, err := repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.SelectionStatistics, ID: "track_1", Value: raw}}}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListPlaylistRecommendations(ctx, c, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	requireRecommendationText(t, recommendationByID(t, page, "analysed"), "あなたへのおすすめ", "あなたの再生傾向から選んだおすすめの曲")
}

func TestRecommendationMostPlayedFallbackTitle(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	played := time.Now().UTC().Add(-time.Hour)
	changes := []repository.EntityChange{}
	for _, id := range []string{"track_1", "track_2", "track_3"} {
		raw, _ := json.Marshal(api.TrackStatistics{PlayCount: "0", LastPlayedAt: &played})
		changes = append(changes, repository.EntityChange{Collection: storage.TrackStatistics, ID: id, Value: raw})
	}
	if _, err := repo.Commit(ctx, repository.CommitRequest{Entities: changes}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListPlaylistRecommendations(ctx, c, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	requireRecommendationText(t, recommendationByID(t, page, "most_played"), "最近再生した曲", "最近再生した曲")
}

func TestRecommendationDecadeMixTitle(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	changes := []repository.EntityChange{}
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("track_%d", i)
		// Clearing the genre text leaves the decade bucket as the only mix.
		track := decode[api.Track](t, map[string]any{"id": id, "albumId": "album_1", "revision": "1", "title": id, "metadata": map[string]any{"artistText": "Artist", "genreText": "", "genres": []string{}, "releaseDate": map[string]any{"year": 1995, "precision": "year"}, "trackNumber": i}, "statistics": map[string]any{"playCount": fmt.Sprint(i)}})
		raw, _ := json.Marshal(track)
		changes = append(changes, repository.EntityChange{Collection: storage.Tracks, ID: id, Value: raw})
	}
	if _, err := repo.Commit(ctx, repository.CommitRequest{Entities: changes}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListPlaylistRecommendations(ctx, c, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	requireRecommendationText(t, recommendationByID(t, page, "decade_mix"), "1990年代ミックス", "1990年代にリリースされた曲を集めたミックス")
}
