package cdrip

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const userAgent = "UXMusic/dev ( https://github.com/HariBote1110/UX-Music )"

var musicBrainzBaseURL = "https://musicbrainz.org"
var coverArtBaseURL = "https://coverartarchive.org"

// One limiter is shared by all MusicBrainz search and detail requests.
type requestLimiter struct {
	mu    sync.Mutex
	last  time.Time
	now   func() time.Time
	sleep func(time.Duration)
}

var mbLimiter = &requestLimiter{now: time.Now, sleep: time.Sleep}

func (l *requestLimiter) do(client *http.Client, req *http.Request) (*http.Response, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.last.IsZero() {
		if delay := time.Second - l.now().Sub(l.last); delay > 0 {
			l.sleep(delay)
		}
	}
	// Keep dispatch inside the reservation, including delayed responses.
	resp, err := client.Do(req)
	l.last = l.now()
	return resp, err
}

func releaseYear(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, err := strconv.Atoi(date[:4])
	if err != nil || year < 1 {
		return 0
	}
	return year
}

// MusicBrainz API response structs (partial)
type mbReleaseResponse struct {
	Releases []mbRelease `json:"releases"`
}

type mbRelease struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	ArtistCredit []mbLabel `json:"artist-credit"`
	Media        []mbMedia `json:"media"`
	Date         string    `json:"date"`
	Score        int       `json:"score,omitempty"`
}

type mbLabel struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
}

// mbCreditString renders a full artist credit ("A feat. B") instead of
// truncating it to the first credited name.
func mbCreditString(credit []mbLabel) string {
	var b strings.Builder
	for _, l := range credit {
		b.WriteString(l.Name)
		b.WriteString(l.JoinPhrase)
	}
	return b.String()
}

// selectMedium picks the medium whose tracks describe the physical disc
// being ripped. Track positions restart on every medium of a multi-disc
// release, so matching against the first medium alone applies the wrong
// disc's titles. The medium whose track count equals the number of ripped
// tracks wins; when no medium matches (or several do), the first medium
// keeps the historical behaviour.
func selectMedium(media []mbMedia, trackCount int) []mbTrack {
	for _, m := range media {
		if len(m.Tracks) == trackCount {
			return m.Tracks
		}
	}
	if len(media) > 0 {
		return media[0].Tracks
	}
	return nil
}

type mbMedia struct {
	Tracks []mbTrack `json:"tracks"`
}

type mbTrack struct {
	Title     string      `json:"title"`
	Position  interface{} `json:"position"` // Can be string or int in JSON
	Recording mbRecording `json:"recording"`
}

type mbRecording struct {
	ArtistCredit []mbLabel `json:"artist-credit"`
}

type caaResponse struct {
	Images []caaImage `json:"images"`
}

type caaImage struct {
	Front bool   `json:"front"`
	Image string `json:"image"`
}

func queryMusicBrainz(reqURL string) (json.RawMessage, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	var resp *http.Response
	if strings.HasPrefix(reqURL, musicBrainzBaseURL+"/ws/") {
		resp, err = mbLimiter.do(client, req)
	} else {
		resp, err = client.Do(req)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, nil // Not found
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("API returned status: %d", resp.StatusCode)
	}

	var data json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func getCoverArtURL(releaseID string) string {
	u := fmt.Sprintf("%s/release/%s", coverArtBaseURL, url.PathEscape(releaseID))
	data, err := queryMusicBrainz(u)
	if err != nil || data == nil {
		return ""
	}

	var res caaResponse
	if err := json.Unmarshal(data, &res); err != nil {
		return ""
	}

	for _, img := range res.Images {
		if img.Front {
			return strings.Replace(img.Image, "http:", "https:", 1)
		}
	}
	if len(res.Images) > 0 {
		return strings.Replace(res.Images[0].Image, "http:", "https:", 1)
	}
	return ""
}

// SearchByTOC searches for metadata using CD TOC
func SearchByTOC(tracks []Track) ([]ReleaseInfo, error) {
	currentOffset := 150
	var offsets []string
	for _, t := range tracks {
		offsets = append(offsets, strconv.Itoa(currentOffset))
		currentOffset += t.Sectors
	}

	// Format: 1 + tracks_count + leadout_sectors + track_offsets...
	// currentOffset is now the leadout sector (start of leadout)
	params := []string{"1", strconv.Itoa(len(tracks)), strconv.Itoa(currentOffset)}
	params = append(params, offsets...)
	tocQuery := strings.Join(params, "+")

	reqURL := fmt.Sprintf("%s/ws/2/discid/-?toc=%s&fmt=json", musicBrainzBaseURL, tocQuery)
	data, err := queryMusicBrainz(reqURL)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return []ReleaseInfo{}, nil
	}

	var res mbReleaseResponse
	if err := json.Unmarshal(data, &res); err != nil {
		// Sometimes discid returns a direct release object if only one match?
		// Currently assuming standard "releases" array structure for simplicity as per nodejs
		return []ReleaseInfo{}, err
	}

	return convertReleases(res.Releases), nil
}

// SearchByText searches for metadata using text query
func SearchByText(query string) ([]ReleaseInfo, error) {
	q := url.QueryEscape(query)
	reqURL := fmt.Sprintf("%s/ws/2/release/?query=%s&fmt=json&limit=15", musicBrainzBaseURL, q)

	data, err := queryMusicBrainz(reqURL)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return []ReleaseInfo{}, nil
	}

	var res mbReleaseResponse
	if err := json.Unmarshal(data, &res); err != nil {
		return []ReleaseInfo{}, err
	}

	return convertReleases(res.Releases), nil
}

// ApplyMetadata fetches detailed info for a release and merges it with tracks
func ApplyMetadata(tracks []Track, releaseID string) (*ReleaseInfo, error) {
	fmt.Printf("[Metadata] Applying metadata for release ID: %s\n", releaseID)
	reqURL := fmt.Sprintf("%s/ws/2/release/%s?inc=artist-credits+recordings&fmt=json", musicBrainzBaseURL, url.PathEscape(releaseID))
	data, err := queryMusicBrainz(reqURL)
	if err != nil || data == nil {
		fmt.Printf("[Metadata] Failed to fetch release: %v\n", err)
		return nil, fmt.Errorf("failed to fetch release details")
	}

	var release mbRelease
	if err := json.Unmarshal(data, &release); err != nil {
		fmt.Printf("[Metadata] Failed to unmarshal release: %v\n", err)
		return nil, err
	}

	fmt.Println("[Metadata] Fetching cover art...")
	artwork := getCoverArtURL(releaseID)
	fmt.Printf("[Metadata] Cover art URL: %s\n", artwork)

	albumArtist := "Unknown Artist"
	if len(release.ArtistCredit) > 0 {
		albumArtist = mbCreditString(release.ArtistCredit)
	}
	albumTitle := release.Title

	mbTracks := selectMedium(release.Media, len(tracks))

	resultTracks := make([]Track, len(tracks))
	copy(resultTracks, tracks)

	for i := range resultTracks {
		resultTracks[i].Year = releaseYear(release.Date)
		resultTracks[i].AlbumArtist = albumArtist
		var match *mbTrack
		hasPositions := false
		for j := range mbTracks {
			position, _ := strconv.Atoi(fmt.Sprint(mbTracks[j].Position))
			if position > 0 {
				hasPositions = true
			}
			if position == resultTracks[i].Number && position > 0 {
				match = &mbTracks[j]
				break
			}
		}
		if match == nil && !hasPositions && i < len(mbTracks) {
			match = &mbTracks[i]
		}

		if match != nil {
			resultTracks[i].Title = match.Title
			resultTracks[i].Album = albumTitle
			if len(match.Recording.ArtistCredit) > 0 {
				resultTracks[i].Artist = mbCreditString(match.Recording.ArtistCredit)
			} else {
				resultTracks[i].Artist = albumArtist
			}
		} else {
			resultTracks[i].Album = albumTitle
			// A lookup miss must not erase per-track artist data the
			// tracks already carry (e.g. from CD-Text).
			if resultTracks[i].Artist == "" {
				resultTracks[i].Artist = albumArtist
			}
		}
	}

	fmt.Println("[Metadata] Metadata application complete")
	return &ReleaseInfo{
		Date:    release.Date,
		Year:    releaseYear(release.Date),
		ID:      release.ID,
		Title:   albumTitle,
		Artist:  albumArtist,
		Tracks:  resultTracks,
		Artwork: artwork,
	}, nil
}

func convertReleases(mbs []mbRelease) []ReleaseInfo {
	result := make([]ReleaseInfo, 0, len(mbs))
	for _, r := range mbs {
		artist := "Unknown"
		if len(r.ArtistCredit) > 0 {
			artist = mbCreditString(r.ArtistCredit)
		}
		result = append(result, ReleaseInfo{
			Date:   r.Date,
			Year:   releaseYear(r.Date),
			ID:     r.ID,
			Title:  r.Title,
			Artist: artist,
		})
	}
	return result
}
