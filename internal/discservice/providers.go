package discservice

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/pkg/cdrip"
)

// HTTPMetadataSource implements the legacy MusicBrainz and VocaDB providers.
// Supply one instance per provider. An injected Client can replace all I/O.
type HTTPMetadataSource struct {
	Provider    string
	Client      *http.Client
	BaseURL     string
	CoverArtURL string
	mu          sync.Mutex
	next        time.Time
}

func (p *HTTPMetadataSource) Name() string { return p.Provider }
func (p *HTTPMetadataSource) get(ctx context.Context, endpoint string, out any) error {
	if e := ctx.Err(); e != nil {
		return failure(e)
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if e != nil {
		return apicore.InvalidRequest()
	}
	req.Header.Set("User-Agent", "UXMusic/dev ( https://github.com/HariBote1110/UX-Music )")
	req.Header.Set("Accept", "application/json")
	if p.Provider == "musicbrainz" {
		p.mu.Lock()
		wait := time.Until(p.next)
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				p.mu.Unlock()
				return failure(ctx.Err())
			case <-timer.C:
			}
		}
		p.next = time.Now().Add(time.Second)
		p.mu.Unlock()
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, e := client.Do(req)
	if e != nil {
		return apicore.DependencyUnavailable()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apicore.DependencyUnavailable()
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); e != nil {
		return apicore.DependencyUnavailable()
	}
	return nil
}
func (p *HTTPMetadataSource) Search(ctx context.Context, d Drive, q api.DiscMetadataSearch) ([]Candidate, error) {
	switch p.Provider {
	case "musicbrainz":
		return p.musicbrainz(ctx, d, q)
	case "vocadb":
		return p.vocadb(ctx, d, q)
	default:
		return nil, apicore.InvalidRequest()
	}
}

type mbArtist struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
}

// creditString renders a full artist credit ("A feat. B") instead of
// truncating it to the first credited name.
func creditString(credit []mbArtist) string {
	var b strings.Builder
	for _, a := range credit {
		b.WriteString(a.Name)
		b.WriteString(a.JoinPhrase)
	}
	return b.String()
}

// mediumTracks returns the tracks of the medium that describes the
// physical disc in the drive. Track positions restart on every medium of
// a multi-disc release, so the first medium is only a fallback: prefer a
// medium whose track count equals the disc's audio track count, breaking
// ties by the closest track-length fit against the TOC.
func mediumTracks(detail mbRelease, d Drive) []mbTrack {
	if len(detail.Media) == 0 {
		return nil
	}
	want := 0
	lengths := map[int]int{}
	for _, t := range d.TOC.Tracks {
		if t.Audio {
			want++
			lengths[t.Number] = t.Length * 1000 / 75 // TOC frames to milliseconds
		}
	}
	best := -1
	bestFit := 0
	for i, m := range detail.Media {
		if len(m.Tracks) != want {
			continue
		}
		fit := 0
		for _, t := range m.Tracks {
			if tocMs, ok := lengths[t.Position]; ok && t.Length > 0 {
				diff := t.Length - tocMs
				if diff < 0 {
					diff = -diff
				}
				fit += diff
			}
		}
		if best < 0 || fit < bestFit {
			best, bestFit = i, fit
		}
	}
	if best >= 0 {
		return detail.Media[best].Tracks
	}
	return detail.Media[0].Tracks
}

type mbTrack struct {
	Position  int    `json:"position"`
	Title     string `json:"title"`
	Length    int    `json:"length"`
	Recording struct {
		ArtistCredit []mbArtist `json:"artist-credit"`
	} `json:"recording"`
}
type mbRelease struct {
	Date         string      `json:"date"`
	ID           string      `json:"id"`
	Title        string      `json:"title"`
	Score        json.Number `json:"score"`
	ArtistCredit []mbArtist  `json:"artist-credit"`
	Media        []struct {
		Tracks []mbTrack `json:"tracks"`
	} `json:"media"`
}

func (p *HTTPMetadataSource) musicbrainz(ctx context.Context, d Drive, q api.DiscMetadataSearch) ([]Candidate, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://musicbrainz.org"
	}
	params := url.Values{"fmt": {"json"}}
	path := "/ws/2/discid/-"
	if q.Text != nil && strings.TrimSpace(*q.Text) != "" {
		path = "/ws/2/release/"
		params.Set("query", *q.Text)
		params.Set("limit", "15")
	} else {
		params.Set("toc", tocText(d.TOC))
	}
	var response struct {
		Releases []mbRelease `json:"releases"`
	}
	if e := p.get(ctx, base+path+"?"+params.Encode(), &response); e != nil {
		return nil, e
	}
	out := []Candidate{}
	var firstErr error
	for _, summary := range response.Releases {
		var detail mbRelease
		if e := p.get(ctx, base+"/ws/2/release/"+url.PathEscape(summary.ID)+"?fmt=json&inc=artist-credits%2Brecordings", &detail); e != nil {
			// One failing release must not destroy the candidates that
			// were already fetched; the error only surfaces when no
			// release could be read at all.
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		artist := ""
		if len(detail.ArtistCredit) > 0 {
			artist = creditString(detail.ArtistCredit)
		}
		release := cdrip.ReleaseInfo{ID: detail.ID, Title: detail.Title, Artist: artist, Year: metadataYear(detail.Date), Tracks: []cdrip.Track{}}
		for _, t := range mediumTracks(detail, d) {
			performer := artist
			if len(t.Recording.ArtistCredit) > 0 {
				performer = creditString(t.Recording.ArtistCredit)
			}
			release.Tracks = append(release.Tracks, cdrip.Track{Number: t.Position, Title: t.Title, Artist: performer, Album: detail.Title, AlbumArtist: artist})
		}
		m := networkCandidate(d, release)
		m.Score, _ = summary.Score.Float64()
		cover := strings.TrimRight(p.CoverArtURL, "/")
		if cover == "" {
			cover = "https://coverartarchive.org"
		}
		var art struct {
			Images []struct {
				Front bool   `json:"front"`
				Image string `json:"image"`
			} `json:"images"`
		}
		if e := p.get(ctx, cover+"/release/"+url.PathEscape(detail.ID), &art); e == nil {
			for _, a := range art.Images {
				if m.ArtworkURL == "" || a.Front {
					m.ArtworkURL = a.Image
				}
				if a.Front {
					break
				}
			}
		} else {
			m.ArtworkWarning = "cover art lookup failed"
		}
		out = append(out, m)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

type vocaTrack struct {
	TrackNumber int `json:"trackNumber"`
	DiscNumber  int `json:"discNumber"`
	Song        struct {
		Name         string `json:"name"`
		ArtistString string `json:"artistString"`
	} `json:"song"`
}

type vocaAlbum struct {
	ReleaseDate *struct {
		Year int `json:"year"`
	} `json:"releaseDate"`
	ID           int    `json:"id"`
	Name         string `json:"name"`
	ArtistString string `json:"artistString"`
	MainPicture  *struct {
		URLOriginal string `json:"urlOriginal"`
	} `json:"mainPicture"`
	Tracks []vocaTrack `json:"tracks"`
}

func (p *HTTPMetadataSource) vocadb(ctx context.Context, d Drive, q api.DiscMetadataSearch) ([]Candidate, error) {
	if q.Text == nil || strings.TrimSpace(*q.Text) == "" {
		return []Candidate{}, nil
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://vocadb.net"
	}
	params := url.Values{"query": {*q.Text}, "maxResults": {"15"}, "fields": {"artists,mainPicture"}, "lang": {"Japanese"}}
	var response struct {
		Items []vocaAlbum `json:"items"`
	}
	if e := p.get(ctx, base+"/api/albums?"+params.Encode(), &response); e != nil {
		return nil, e
	}
	out := []Candidate{}
	var firstErr error
	for rank, summary := range response.Items {
		var detail vocaAlbum
		if e := p.get(ctx, base+"/api/albums/"+strconv.Itoa(summary.ID)+"?fields=tracks,mainPicture&lang=Japanese", &detail); e != nil {
			// Skip a failing album instead of losing the whole result
			// set; the error only surfaces when nothing could be read.
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		release := cdrip.ReleaseInfo{ID: "vocadb:" + strconv.Itoa(detail.ID), Title: detail.Name, Artist: detail.ArtistString, Tracks: []cdrip.Track{}}
		if detail.ReleaseDate != nil {
			release.Year = detail.ReleaseDate.Year
		}
		if detail.MainPicture != nil {
			release.Artwork = detail.MainPicture.URLOriginal
		}
		for _, t := range discTracks(detail, d) {
			release.Tracks = append(release.Tracks, cdrip.Track{Number: t.TrackNumber, Title: t.Song.Name, Artist: t.Song.ArtistString, Album: detail.Name, AlbumArtist: detail.ArtistString})
		}
		m := networkCandidate(d, release)
		m.Score = float64(len(response.Items) - rank)
		out = append(out, m)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// discTracks returns the tracks of the album disc that matches the
// physical disc in the drive. Track numbers restart on every disc, so
// keeping only disc 1 truncates multi-disc albums and yields an empty
// track list for a later disc. The disc whose track count equals the
// disc's audio track count wins; disc 1 remains the fallback.
func discTracks(detail vocaAlbum, d Drive) []vocaTrack {
	want := 0
	for _, t := range d.TOC.Tracks {
		if t.Audio {
			want++
		}
	}
	groups := map[int][]int{}
	order := []int{}
	for i, t := range detail.Tracks {
		disc := t.DiscNumber
		if disc == 0 {
			disc = 1
		}
		if _, ok := groups[disc]; !ok {
			order = append(order, disc)
		}
		groups[disc] = append(groups[disc], i)
	}
	sort.Ints(order)
	chosen := 1
	if _, ok := groups[chosen]; !ok && len(order) > 0 {
		chosen = order[0]
	}
	for _, disc := range order {
		if len(groups[disc]) == want {
			chosen = disc
			break
		}
	}
	out := []vocaTrack{}
	for _, i := range groups[chosen] {
		out = append(out, detail.Tracks[i])
	}
	return out
}
func networkCandidate(d Drive, r cdrip.ReleaseInfo) Candidate {
	// Keep the provider's track count, so selection can reject another pressing.
	candidateDrive := Drive{TOC: cdrip.TOC{Tracks: []cdrip.TOCTrack{}}}
	for _, t := range r.Tracks {
		length := 0
		for _, physical := range d.TOC.Tracks {
			if physical.Number == t.Number {
				length = physical.Length
			}
		}
		candidateDrive.TOC.Tracks = append(candidateDrive.TOC.Tracks, cdrip.TOCTrack{Number: t.Number, Length: length, Audio: true})
	}
	return fromRelease(candidateDrive, r)
}

var _ MetadataSource = (*HTTPMetadataSource)(nil)

// CDTextSource projects metadata supplied by the host's physical drive probe.
type CDTextSource struct{}

func (CDTextSource) Name() string { return "cdtext" }
func (CDTextSource) Search(ctx context.Context, d Drive, _ api.DiscMetadataSearch) ([]Candidate, error) {
	if e := ctx.Err(); e != nil {
		return nil, failure(e)
	}
	if d.CDText == nil {
		return []Candidate{}, nil
	}
	m := fromRelease(d, *d.CDText)
	if m.Metadata.ReleaseId == "" {
		m.Metadata.ReleaseId = "cdtext:" + DiscID(d.TOC)
	}
	return []Candidate{m}, nil
}

func metadataYear(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, e := strconv.Atoi(date[:4])
	if e != nil || year < 1 {
		return 0
	}
	return year
}
