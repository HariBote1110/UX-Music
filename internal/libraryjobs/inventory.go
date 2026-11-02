package libraryjobs

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
)

type inventory struct {
	tracks                        map[string]api.Track
	albums                        map[string]api.Album
	artists                       map[string]api.Artist
	locators                      map[string]api.FileLocator
	albumsTouched, artistsTouched map[string]bool
}

func loadInventory(snap repository.Snapshot) (inventory, error) {
	v := inventory{albumsTouched: map[string]bool{}, artistsTouched: map[string]bool{}}
	var e error
	v.tracks, e = list[api.Track](snap, storage.Tracks)
	if e != nil {
		return v, e
	}
	v.albums, e = list[api.Album](snap, storage.Albums)
	if e != nil {
		return v, e
	}
	v.artists, e = list[api.Artist](snap, storage.Artists)
	if e != nil {
		return v, e
	}
	v.locators, e = list[api.FileLocator](snap, storage.FileLocators)
	return v, e
}
func (v *inventory) touch(tr api.Track) {
	if tr.AlbumId != nil {
		v.albumsTouched[*tr.AlbumId] = true
		if a, ok := v.albums[*tr.AlbumId]; ok {
			for _, c := range a.Artists {
				v.artistsTouched[c.ArtistId] = true
			}
		}
	}
	for _, c := range tr.Artists {
		v.artistsTouched[c.ArtistId] = true
	}
}
func normal(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
func (v *inventory) artist(s *Service, name, rev string) api.ArtistCredit {
	id := ""
	matches := 0
	for key, a := range v.artists {
		if normal(a.Name) == normal(name) {
			id = key
			matches++
		}
	}
	if matches != 1 {
		id = s.options.IDs.ID("artist", normal(name))
	}
	if _, ok := v.artists[id]; !ok {
		v.artists[id] = api.Artist{Id: id, Name: name, Revision: rev, TracksPageRef: pageRef("/artists/"+id+"/tracks", rev), AlbumsPageRef: pageRef("/artists/"+id+"/albums", rev)}
	}
	return api.ArtistCredit{ArtistId: id, Name: name}
}
func pageRef(resource, rev string) api.PageRef {
	return api.PageRef{Resource: resource, Cursor: "initial", SnapshotRevision: rev}
}
func (r *runner) newTrack(v *inventory, song scanner.Song, rev string) (api.Track, error) {
	if song.Title == "" {
		song.Title = filepath.Base(song.Path)
	}
	if song.Artist == "" {
		song.Artist = "Unknown Artist"
	}
	if song.Album == "" {
		song.Album = "Unknown Album"
	}
	if song.AlbumArtist == "" {
		song.AlbumArtist = song.Artist
	}
	credit := v.artist(r.service, song.Artist, rev)
	albumCredit := v.artist(r.service, song.AlbumArtist, rev)
	albumID := ""
	matches := 0
	for id, a := range v.albums {
		if normal(a.Title) == normal(song.Album) && len(a.Artists) == 1 && a.Artists[0].ArtistId == albumCredit.ArtistId {
			albumID = id
			matches++
		}
	}
	if matches != 1 {
		albumID = r.service.options.IDs.ID("album", normal(song.Album)+"\x00"+albumCredit.ArtistId)
	}
	if _, ok := v.albums[albumID]; !ok {
		v.albums[albumID] = api.Album{Id: albumID, Title: song.Album, Artists: []api.ArtistCredit{albumCredit}, TrackOrder: []string{}, Revision: rev, TracksPageRef: pageRef("/albums/"+albumID+"/tracks", rev)}
	}
	format := api.OriginalTechnicalMetadataFormat(strings.TrimPrefix(strings.ToLower(song.FileType), "."))
	if !format.Valid() {
		format = "unknown"
	}
	tech := api.OriginalTechnicalMetadata{Format: format, FormatLabel: song.FileType}
	if song.FileSize >= 0 {
		size := fmt.Sprint(song.FileSize)
		tech.ByteSize = &size
	}
	if song.SampleRate > 0 {
		tech.SampleRateHz = &song.SampleRate
	}
	if song.BitDepth > 0 && (format == "wav" || format == "flac" || format == "aiff" || format == "alac") {
		tech.BitDepth = &song.BitDepth
	}
	meta := api.TrackMetadata{ArtistText: song.Artist, AlbumArtistText: song.AlbumArtist, ComposerText: song.Composer, GenreText: song.Genre, Composers: []api.Credit{}, Genres: []string{}, OriginalTechnicalMetadata: tech}
	if song.Genre != "" {
		meta.Genres = []string{song.Genre}
	}
	if song.TrackNumber > 0 {
		meta.TrackNumber = &song.TrackNumber
	}
	if song.TrackTotal > 0 {
		meta.TrackTotal = &song.TrackTotal
	}
	if song.DiscNumber > 0 {
		meta.DiscNumber = &song.DiscNumber
	}
	if song.DiscTotal > 0 {
		meta.DiscTotal = &song.DiscTotal
	}
	var source api.TrackSource
	if e := source.FromFileTrackSource(api.FileTrackSource{Kind: "file"}); e != nil {
		return api.Track{}, apicore.InternalError()
	}
	tr := api.Track{Id: r.service.options.IDs.ID("track", song.Path), Title: song.Title, AlbumId: &albumID, Artists: []api.ArtistCredit{credit}, Revision: rev, Metadata: meta, Source: source, Statistics: api.TrackStatistics{PlayCount: "0"}, Availability: api.TrackAvailability{LocalAudio: true, Playable: true, RemoteDeviceIds: []string{}, Revision: rev, State: "local"}}
	if song.Duration > 0 {
		tr.DurationSeconds = &song.Duration
	}
	return tr, nil
}
func (v *inventory) rebuild(q *repository.CommitRequest, rev string) {
	for id := range v.albumsTouched {
		a, ok := v.albums[id]
		if !ok {
			continue
		}
		ids := []string{}
		for trackID, tr := range v.tracks {
			if tr.AlbumId != nil && *tr.AlbumId == id {
				ids = append(ids, trackID)
			}
		}
		if len(ids) == 0 {
			delete(v.albums, id)
			remove(q, storage.Albums, id)
			continue
		}
		// Preserve explicit album order and append new tracks in tag order.
		remaining := map[string]bool{}
		for _, trackID := range ids {
			remaining[trackID] = true
		}
		order := []string{}
		for _, trackID := range a.TrackOrder {
			if remaining[trackID] {
				order = append(order, trackID)
				delete(remaining, trackID)
			}
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := v.tracks[ids[i]], v.tracks[ids[j]]
			value := func(n *int) int {
				if n == nil {
					return 0
				}
				return *n
			}
			if value(a.Metadata.DiscNumber) != value(b.Metadata.DiscNumber) {
				return value(a.Metadata.DiscNumber) < value(b.Metadata.DiscNumber)
			}
			if value(a.Metadata.TrackNumber) != value(b.Metadata.TrackNumber) {
				return value(a.Metadata.TrackNumber) < value(b.Metadata.TrackNumber)
			}
			return ids[i] < ids[j]
		})
		for _, trackID := range ids {
			if remaining[trackID] {
				order = append(order, trackID)
			}
		}
		a.TrackOrder = order
		a.TrackCount = len(ids)
		a.Revision = rev
		a.TracksPageRef = pageRef("/albums/"+id+"/tracks", rev)
		v.albums[id] = a
		put(q, storage.Albums, id, a)
	}
	for id := range v.artistsTouched {
		a, ok := v.artists[id]
		if !ok {
			continue
		}
		used := false
		for _, tr := range v.tracks {
			for _, credit := range tr.Artists {
				if credit.ArtistId == id {
					used = true
				}
			}
		}
		for _, album := range v.albums {
			for _, credit := range album.Artists {
				if credit.ArtistId == id {
					used = true
				}
			}
		}
		if !used {
			delete(v.artists, id)
			remove(q, storage.Artists, id)
		} else {
			a.Revision = rev
			a.AlbumsPageRef = pageRef("/artists/"+id+"/albums", rev)
			a.TracksPageRef = pageRef("/artists/"+id+"/tracks", rev)
			v.artists[id] = a
			put(q, storage.Artists, id, a)
		}
	}
}
