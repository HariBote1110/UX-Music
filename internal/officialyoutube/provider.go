package officialyoutube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// HTTPProvider uses only the official structured metadata endpoints. Client may
// replace the transport in tests; endpoint addresses cannot be supplied by users.
type HTTPProvider struct {
	Client *http.Client
	APIKey func() string
}

func (p *HTTPProvider) get(ctx context.Context, endpoint string, q url.Values, out any) error {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if e != nil {
		return apicore.InternalError()
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	// Keep caller-supplied clients immutable and never follow endpoint redirects.
	isolated := *client
	isolated.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := isolated.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		return apicore.DependencyUnavailable()
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return apicore.NotFound()
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return apicore.CapabilityUnavailable()
	}
	if resp.StatusCode != 200 {
		return apicore.DependencyUnavailable()
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out) != nil {
		return apicore.DependencyUnavailable()
	}
	return nil
}
func (p *HTTPProvider) key() string {
	if p.APIKey == nil {
		return ""
	}
	return p.APIKey()
}
func unavailableResult(id string) api.YouTubeResolutionResult {
	return decodeResult(map[string]any{"kind": "youTubeResolutionResult", "videoId": id, "canonicalUrl": canonical(id), "title": id, "captions": []string{}, "contentLoudness": map[string]any{"status": "unavailable", "unavailableReason": "official metadata does not provide content loudness"}})
}
func decodeResult(v any) api.YouTubeResolutionResult {
	var r api.YouTubeResolutionResult
	_ = json.Unmarshal(raw(v), &r)
	return r
}
func normaliseResult(id string, r api.YouTubeResolutionResult) api.YouTubeResolutionResult {
	r.Kind = "youTubeResolutionResult"
	r.VideoId = id
	r.CanonicalUrl = canonical(id)
	if r.Captions == nil {
		r.Captions = []string{}
	}
	missing := []string{}
	if r.Author == nil {
		missing = append(missing, "author")
	}
	if r.DurationSeconds == nil {
		missing = append(missing, "durationSeconds")
	}
	if r.Description == nil {
		missing = append(missing, "description")
	}
	if r.Artwork == nil {
		missing = append(missing, "artwork")
	}
	if r.CaptionTracks == nil {
		missing = append(missing, "captionTracks")
	}
	if r.ContentLoudness == nil {
		r.ContentLoudness = unavailableResult(id).ContentLoudness
	}
	if r.ContentLoudness.Status == "unavailable" {
		missing = append(missing, "contentLoudness")
	}
	r.UnavailableFields = &missing
	return r
}
func (p *HTTPProvider) Video(ctx context.Context, id string) (api.YouTubeResolutionResult, error) {
	r := unavailableResult(id)
	var v struct {
		Title     string `json:"title"`
		Author    string `json:"author_name"`
		Thumbnail string `json:"thumbnail_url"`
	}
	e := p.get(ctx, "https://www.youtube.com/oembed", url.Values{"url": {canonical(id)}, "format": {"json"}}, &v)
	if e != nil {
		return r, e
	}
	r.Title = v.Title
	r.Author = &v.Author
	key := p.key()
	if key != "" {
		var data struct {
			Items []struct {
				Snippet struct {
					Title        string
					Description  string
					ChannelTitle string
				}
				ContentDetails struct{ Duration string }
			}
		}
		e = p.get(ctx, "https://www.googleapis.com/youtube/v3/videos", url.Values{"part": {"snippet,contentDetails"}, "id": {id}, "key": {key}}, &data)
		if e != nil {
			return r, e
		}
		if len(data.Items) == 0 {
			return r, apicore.NotFound()
		}
		item := data.Items[0]
		r.Title = item.Snippet.Title
		r.Author = &item.Snippet.ChannelTitle
		r.Description = &item.Snippet.Description
		if duration, ok := isoDuration(item.ContentDetails.Duration); ok {
			r.DurationSeconds = &duration
		}
		var captions struct {
			Items []struct {
				ID      string
				Snippet struct {
					Language  string
					Name      string
					TrackKind string
				}
			}
		}
		if e = p.get(ctx, "https://www.googleapis.com/youtube/v3/captions", url.Values{"part": {"snippet"}, "videoId": {id}, "key": {key}}, &captions); e == nil {
			tracks := []api.YouTubeCaptionTrack{}
			for _, c := range captions.Items {
				kind := api.YouTubeCaptionTrackKind("manual")
				if c.Snippet.TrackKind == "ASR" {
					kind = "automatic"
				}
				tracks = append(tracks, api.YouTubeCaptionTrack{CaptionId: c.ID, LanguageCode: c.Snippet.Language, Label: c.Snippet.Name, Kind: kind})
				r.Captions = append(r.Captions, c.ID)
			}
			r.CaptionTracks = &tracks
		} else if ctx.Err() != nil {
			return r, failure(ctx.Err())
		}
	}
	return normaliseResult(id, r), nil
}

var durationPattern = regexp.MustCompile(`^P(?:(\d+)D)?T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?$`)

func isoDuration(v string) (float64, bool) {
	m := durationPattern.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	total := 0.0
	for i, scale := range []float64{86400, 3600, 60, 1} {
		if m[i+1] != "" {
			n, e := strconv.ParseFloat(m[i+1], 64)
			if e != nil {
				return 0, false
			}
			total += n * scale
		}
	}
	return total, true
}
func (p *HTTPProvider) Playlist(ctx context.Context, id string) (PlaylistMetadata, error) {
	result := PlaylistMetadata{Items: []PlaylistVideo{}}
	key := p.key()
	if key == "" {
		return result, apicore.CapabilityUnavailable()
	}
	var info struct {
		Items []struct{ Snippet struct{ Title string } }
	}
	if e := p.get(ctx, "https://www.googleapis.com/youtube/v3/playlists", url.Values{"part": {"snippet"}, "id": {id}, "key": {key}}, &info); e != nil {
		return result, e
	}
	if len(info.Items) == 0 {
		return result, apicore.NotFound()
	}
	result.Title = info.Items[0].Snippet.Title
	token := ""
	seen := map[string]bool{}
	for {
		var page struct {
			NextPageToken string
			Items         []struct {
				Snippet struct {
					Title      string
					ResourceID struct{ VideoID string }
				}
				Status struct{ PrivacyStatus string }
			}
		}
		if e := p.get(ctx, "https://www.googleapis.com/youtube/v3/playlistItems", url.Values{"part": {"snippet,status"}, "playlistId": {id}, "key": {key}, "maxResults": {"50"}, "pageToken": {token}}, &page); e != nil {
			return result, e
		}
		for _, v := range page.Items {
			reason := ""
			if v.Status.PrivacyStatus == "private" {
				reason = "private"
			}
			if !videoPattern.MatchString(v.Snippet.ResourceID.VideoID) {
				reason = "unavailable"
			}
			m := unavailableResult(v.Snippet.ResourceID.VideoID)
			m.Title = v.Snippet.Title
			result.Items = append(result.Items, PlaylistVideo{VideoID: v.Snippet.ResourceID.VideoID, SkipReason: reason, Metadata: &m})
			if len(result.Items) > 5000 {
				return result, apicore.PayloadTooLarge()
			}
		}
		if page.NextPageToken == "" {
			break
		}
		if seen[page.NextPageToken] {
			return result, apicore.DependencyUnavailable()
		}
		seen[page.NextPageToken] = true
		token = page.NextPageToken
	}
	return result, nil
}
