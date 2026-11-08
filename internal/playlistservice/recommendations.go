package playlistservice

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type recommendation struct {
	id          string
	kind        api.PlaylistRecommendationKind
	title       string
	description string
	tracks      []api.Track
}

// recommendations ports the legacy situation buckets using a stable ID order
// wherever the old library insertion order is no longer available.
func recommendations(snap repository.Snapshot, now time.Time) ([]recommendation, string, error) {
	tracks, err := all[api.Track](snap, storage.Tracks)
	if err != nil {
		return nil, "", err
	}
	stats, err := entities(snap, storage.TrackStatistics)
	if err != nil {
		return nil, "", err
	}
	statistics := make(map[string]api.TrackStatistics, len(stats))
	for _, entity := range stats {
		var stat api.TrackStatistics
		if err = json.Unmarshal(entity.Value, &stat); err != nil {
			return nil, "", failure(err)
		}
		statistics[entity.ID] = stat
	}
	for i := range tracks {
		if stat, ok := statistics[tracks[i].Id]; ok {
			tracks[i].Statistics = stat
		}
	}
	selections, err := entities(snap, storage.SelectionStatistics)
	if err != nil {
		return nil, "", err
	}
	scores := map[string]float64{}
	for _, entity := range selections {
		var stat api.SelectionStatistic
		if err = json.Unmarshal(entity.Value, &stat); err != nil {
			return nil, "", failure(err)
		}
		scores[entity.ID] = stat.Score
	}
	seed := now.UTC().Truncate(24 * time.Hour).Unix()
	// Include the clock in the version: daily choices and the rediscovery cutoff
	// must invalidate an earlier reference even without a repository write.
	digest := sha256.Sum256(encoded([]any{snap.Revision(), now.UTC().Format("2006-01-02"), "situation-v1"}))
	version := strconv.FormatUint(binary.BigEndian.Uint64(digest[:8]), 10)
	out := []recommendation{}
	appendBucket := func(id string, kind api.PlaylistRecommendationKind, pool []api.Track, title, description string) {
		if len(pool) > 0 {
			out = append(out, recommendation{id, kind, title, description, pool[:min(20, len(pool))]})
		}
	}
	recent := append([]api.Track{}, tracks...)
	sort.SliceStable(recent, func(i, j int) bool { return unsigned(recent[i].Revision) > unsigned(recent[j].Revision) })
	appendBucket("recently_added", "recent", recent, "最近追加した曲", "最近ライブラリに追加した曲")
	most := []api.Track{}
	for _, track := range tracks {
		if unsigned(track.Statistics.PlayCount) > 0 {
			most = append(most, track)
		}
	}
	sort.SliceStable(most, func(i, j int) bool {
		return unsigned(most[i].Statistics.PlayCount) > unsigned(most[j].Statistics.PlayCount)
	})
	mostTitle, mostDescription := "よく聴く曲", "再生回数が多い曲"
	if len(most) == 0 {
		mostTitle, mostDescription = "最近再生した曲", "最近再生した曲"
		for _, track := range tracks {
			if track.Statistics.LastPlayedAt != nil {
				most = append(most, track)
			}
		}
		sort.SliceStable(most, func(i, j int) bool { return most[i].Statistics.LastPlayedAt.After(*most[j].Statistics.LastPlayedAt) })
	}
	appendBucket("most_played", "mostPlayed", most, mostTitle, mostDescription)
	if len(tracks) > 1 {
		pool := []api.Track{}
		step := max(1, len(tracks)/20)
		for i := 0; i < len(tracks) && len(pool) < 20; i += step {
			pool = append(pool, tracks[i])
		}
		appendBucket("random_pick", "random", pool, "ランダムピック", "ライブラリからランダムに選んだ曲")
	}
	stale := []api.Track{}
	// A daily cutoff keeps the selection stable throughout the advertised day.
	cutoff := now.UTC().Truncate(24 * time.Hour).Add(-30 * 24 * time.Hour)
	for _, track := range tracks {
		if unsigned(track.Statistics.PlayCount) > 0 && (track.Statistics.LastPlayedAt == nil || !track.Statistics.LastPlayedAt.After(cutoff)) {
			stale = append(stale, track)
		}
	}
	last := func(track api.Track) time.Time {
		if track.Statistics.LastPlayedAt != nil {
			return *track.Statistics.LastPlayedAt
		}
		return time.Time{}
	}
	sort.SliceStable(stale, func(i, j int) bool { return last(stale[i]).Before(last(stale[j])) })
	appendBucket("rediscover", "analysed", stale, "聴き返したい曲", "しばらく再生していない、よく聴いていた曲")
	artistPools := map[string][]api.Track{}
	weights := map[string]float64{}
	albumPools := map[string][]api.Track{}
	albumWeights := map[string]float64{}
	genrePools := map[string][]api.Track{}
	decadePools := map[string][]api.Track{}
	for _, track := range tracks {
		artist := strings.TrimSpace(track.Metadata.ArtistText)
		if artist != "" {
			artistPools[artist] = append(artistPools[artist], track)
			weights[artist] += float64(unsigned(track.Statistics.PlayCount))
		}
		if track.AlbumId != nil {
			albumPools[*track.AlbumId] = append(albumPools[*track.AlbumId], track)
			albumWeights[*track.AlbumId] += float64(unsigned(track.Statistics.PlayCount))
		}
		genre := strings.TrimSpace(track.Metadata.GenreText)
		if genre != "" {
			genrePools[genre] = append(genrePools[genre], track)
		}
		if date := track.Metadata.ReleaseDate; date != nil && date.Year > 0 {
			decade := strconv.Itoa(date.Year / 10 * 10)
			decadePools[decade] = append(decadePools[decade], track)
		}
	}
	artists := []string{}
	total := 0.0
	for artist, weight := range weights {
		if weight > 0 {
			artists = append(artists, artist)
		}
	}
	sort.Strings(artists)
	for _, artist := range artists {
		total += weights[artist]
	}
	if total > 0 {
		pick := rand.New(rand.NewSource(seed)).Float64() * total
		for _, artist := range artists {
			pick -= weights[artist]
			if pick < 0 {
				appendBucket("artist_spotlight", "analysed", artistPools[artist], artist+" の特集", "よく聴いているアーティストの特集")
				break
			}
		}
	}
	albums := []string{}
	for album, weight := range albumWeights {
		if weight > 0 {
			albums = append(albums, album)
		}
	}
	sort.Slice(albums, func(i, j int) bool {
		a, b := albums[i], albums[j]
		if albumWeights[a] != albumWeights[b] {
			return albumWeights[a] > albumWeights[b]
		}
		return a < b
	})
	deep := []api.Track{}
	for _, album := range albums {
		pool := albumPools[album]
		sort.SliceStable(pool, func(i, j int) bool {
			return unsigned(pool[i].Statistics.PlayCount) < unsigned(pool[j].Statistics.PlayCount)
		})
		deep = append(deep, pool...)
	}
	appendBucket("album_deep_cut", "analysed", deep, "アルバムの隠れた名曲", "よく聴くアルバムの中で、まだあまり再生していない曲")
	mixID := "genre_mix"
	pools := genrePools
	if len(pools) == 0 {
		mixID = "decade_mix"
		pools = decadePools
	}
	keys := []string{}
	for key := range pools {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		index := int((seed%int64(len(keys)) + int64(len(keys))) % int64(len(keys)))
		chosen := keys[index]
		title, description := chosen+" ミックス", "「"+chosen+"」ジャンルの曲を集めたミックス"
		if mixID == "decade_mix" {
			title, description = chosen+"年代ミックス", chosen+"年代にリリースされた曲を集めたミックス"
		}
		appendBucket(mixID, "analysed", pools[chosen], title, description)
	}
	// Legacy scores increase on skips: lower scores are preferred. Tracks
	// without a recorded skip retain their zero penalty.
	if len(scores) > 0 {
		analysed := append([]api.Track{}, tracks...)
		sort.SliceStable(analysed, func(i, j int) bool { return scores[analysed[i].Id] < scores[analysed[j].Id] })
		appendBucket("analysed", "analysed", analysed, "あなたへのおすすめ", "あなたの再生傾向から選んだおすすめの曲")
	}
	return out, version, nil
}

func (s *Service) ListPlaylistRecommendations(ctx context.Context, c application.Caller, r api.ListPlaylistRecommendationsRequest) (api.PlaylistRecommendationPage, error) {
	var out api.PlaylistRecommendationPage
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return out, err
	}
	defer snap.Close()
	buckets, version, err := recommendations(snap, s.options.Clock())
	if err != nil {
		return out, err
	}
	q := query(r.Query)
	start, end, err := s.page(c, "recommendations", version, version, q, len(buckets))
	if err != nil {
		return out, err
	}
	out = api.PlaylistRecommendationPage{Items: []api.PlaylistRecommendation{}, Revision: version, EventWatermark: "0", SnapshotCursor: s.cursor(c, "recommendations", version, queryBinding(q), start)}
	for _, bucket := range buckets[start:end] {
		resource := "recommendations/" + bucket.id + "/tracks"
		out.Items = append(out.Items, api.PlaylistRecommendation{Id: bucket.id, Kind: bucket.kind, Title: bucket.title, Description: pointer(bucket.description), SelectionVersion: version, TracksPageRef: api.PageRef{Resource: resource, SnapshotRevision: version, Cursor: s.cursor(c, resource, version, "", 0)}})
	}
	if end < len(buckets) {
		out.NextCursor = pointer(s.cursor(c, "recommendations", version, queryBinding(q), end))
	}
	return out, nil
}
func (s *Service) RecommendationTrackIds(ctx context.Context, c application.Caller, ref api.CollectionRef) ([]api.TrackId, error) {
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	return s.recommendationTrackIDs(snap, ref)
}
func (s *Service) recommendationTrackIDs(snap repository.Snapshot, ref api.CollectionRef) ([]api.TrackId, error) {
	if ref.Kind != "recommendation" || ref.Id == nil {
		return nil, apicore.InvalidRequest()
	}
	buckets, version, err := recommendations(snap, s.options.Clock())
	if err != nil {
		return nil, err
	}
	if ref.Revision != version {
		return nil, precondition(version)
	}
	for _, bucket := range buckets {
		if bucket.id == *ref.Id {
			ids := make([]string, 0, len(bucket.tracks))
			for _, track := range bucket.tracks {
				ids = append(ids, track.Id)
			}
			return ids, nil
		}
	}
	return nil, apicore.NotFound()
}

func (s *Service) ListPlaylistRecommendationTracks(ctx context.Context, c application.Caller, r api.ListPlaylistRecommendationTracksRequest) (api.TrackPage, error) {
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return api.TrackPage{}, err
	}
	defer snap.Close()
	buckets, version, err := recommendations(snap, s.options.Clock())
	if err != nil {
		return api.TrackPage{}, err
	}
	for _, bucket := range buckets {
		if bucket.id != r.Path.Id {
			continue
		}
		resource := "recommendations/" + bucket.id + "/tracks"
		q := query(r.Query)
		start, end, err := s.page(c, resource, version, version, q, len(bucket.tracks))
		if err != nil {
			return api.TrackPage{}, err
		}
		out := api.TrackPage{Items: append([]api.Track{}, bucket.tracks[start:end]...), Revision: version, EventWatermark: "0", SnapshotCursor: s.cursor(c, resource, version, queryBinding(q), start)}
		if end < len(bucket.tracks) {
			out.NextCursor = pointer(s.cursor(c, resource, version, queryBinding(q), end))
		}
		return out, nil
	}
	return api.TrackPage{}, apicore.NotFound()
}
