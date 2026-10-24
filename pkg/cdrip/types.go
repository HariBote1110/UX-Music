package cdrip

// Track represents a single audio track on a CD
type Track struct {
	Year        int    `json:"year,omitempty"`
	AlbumArtist string `json:"albumArtist,omitempty"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Sectors     int    `json:"sectors"`
	Length      string `json:"length,omitempty"` // Derived from sectors if needed
}

// ReleaseInfo represents metadata for a CD release
type ReleaseInfo struct {
	Date    string  `json:"date"`
	Year    int     `json:"year"`
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Artist  string  `json:"artist"`
	Tracks  []Track `json:"tracks"`
	Artwork string  `json:"artwork,omitempty"`
}

// RipOptions configuration for the ripping process
type RipOptions struct {
	ArtworkPath string `json:"artworkPath,omitempty"`
	Format      string `json:"format"`      // flac, wav, mp3, aac, alac
	Bitrate     string `json:"bitrate"`     // e.g., "320k"
	ArtworkURL  string `json:"artworkUrl"`  // HTTP/HTTPS URL to embed as artwork
	ArtworkData string `json:"artworkData"` // base64 data URL (data:image/...;base64,...) for local files
	Mode        string `json:"mode"`        // "paranoia" (default) or "burst"
}

// RipProgress represents the progress of ripping a track
type RipProgress struct {
	TrackNumber int     `json:"trackNumber"`
	Status      string  `json:"status"` // ripping, encoding, completed, error, cancelled
	Percent     float64 `json:"percent"`
	Error       string  `json:"error,omitempty"`
}

// RipFailure describes an individual track that could not be imported.
type RipFailure struct {
	TrackNumber int    `json:"trackNumber"`
	Title       string `json:"title"`
	Error       string `json:"error"`
}

// RipResult retains completed paths even when other tracks fail or are cancelled.
type RipResult struct {
	Paths          []string     `json:"-"`
	Failed         []RipFailure `json:"failed"`
	Cancelled      bool         `json:"cancelled"`
	ArtworkWarning string       `json:"artworkWarning,omitempty"`
}
