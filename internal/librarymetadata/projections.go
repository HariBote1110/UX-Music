package librarymetadata

import (
	"encoding/json"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func normal(text string) string { return strings.ToLower(strings.TrimSpace(text)) }
func all[T any](snap repository.Snapshot, col string) ([]T, error) {
	out := []T{}
	after := ""
	for {
		entities, cursor := snap.List(col, repository.ListOptions{After: after, Limit: 200})
		for _, entity := range entities {
			var value T
			if json.Unmarshal(entity.Value, &value) != nil {
				return nil, apicore.InternalError()
			}
			out = append(out, value)
		}
		if snap.Err() != nil {
			return nil, failure(snap.Err())
		}
		if cursor == "" {
			return out, nil
		}
		after = cursor
	}
}
func planned[T any](snap repository.Snapshot, q *repository.CommitRequest, col, id string) (T, error) {
	for i := len(q.Entities) - 1; i >= 0; i-- {
		v := q.Entities[i]
		if v.Collection == col && v.ID == id {
			var out T
			if v.Delete {
				return out, apicore.NotFound()
			}
			if json.Unmarshal(v.Value, &out) != nil {
				return out, apicore.InternalError()
			}
			return out, nil
		}
	}
	return load[T](snap, col, id)
}
func pageReference(resource, revision string) api.PageRef {
	return api.PageRef{Resource: resource, Cursor: "initial", SnapshotRevision: revision}
}
func artistCredit(snap repository.Snapshot, q *repository.CommitRequest, name, revision string) (api.ArtistCredit, error) {
	artists, e := all[api.Artist](snap, storage.Artists)
	if e != nil {
		return api.ArtistCredit{}, e
	}
	id := ""
	matches := 0
	for _, a := range artists {
		if normal(a.Name) == normal(name) {
			id = a.Id
			matches++
		}
	}
	if matches != 1 {
		id = "artist_" + digest(raw(normal(name)))[:32]
	}
	artist := api.Artist{Id: id, Name: name, Revision: revision, AlbumsPageRef: pageReference("/artists/"+id+"/albums", revision), TracksPageRef: pageReference("/artists/"+id+"/tracks", revision)}
	put(q, storage.Artists, id, artist)
	return api.ArtistCredit{ArtistId: id, Name: name}, nil
}
func refreshCredits(snap repository.Snapshot, q *repository.CommitRequest, tr *api.Track, revision string) error {
	previous := tr.Artists
	tr.Artists = []api.ArtistCredit{}
	if strings.TrimSpace(tr.Metadata.ArtistText) != "" {
		credit, e := artistCredit(snap, q, tr.Metadata.ArtistText, revision)
		if e != nil {
			return e
		}
		tr.Artists = append(tr.Artists, credit)
	}
	for _, credit := range previous {
		artist, e := planned[api.Artist](snap, q, storage.Artists, credit.ArtistId)
		if e != nil {
			var exists bool
			_, exists = snap.Get(storage.Artists, credit.ArtistId)
			if !exists && snap.Err() == nil {
				continue
			}
			return e
		}
		artist.Revision = revision
		artist.TracksPageRef = pageReference("/artists/"+artist.Id+"/tracks", revision)
		artist.AlbumsPageRef = pageReference("/artists/"+artist.Id+"/albums", revision)
		put(q, storage.Artists, artist.Id, artist)
	}
	return nil
}
func reloadAlbum(snap repository.Snapshot, q *repository.CommitRequest, tr *api.Track, title, revision string) error {
	if title == "" {
		tr.AlbumId = nil
		return nil
	}
	name := tr.Metadata.AlbumArtistText
	if strings.TrimSpace(name) == "" {
		// A whitespace-only album artist is no credit at all; refreshCredits
		// already treats whitespace-only artist text the same way.
		name = tr.Metadata.ArtistText
	}
	credits := []api.ArtistCredit{}
	if name != "" {
		credit, e := artistCredit(snap, q, name, revision)
		if e != nil {
			return e
		}
		credits = append(credits, credit)
	}
	albums, e := all[api.Album](snap, storage.Albums)
	if e != nil {
		return e
	}
	for _, a := range albums {
		sameArtists := len(a.Artists) == len(credits)
		if sameArtists {
			for i := range credits {
				if a.Artists[i].ArtistId != credits[i].ArtistId {
					sameArtists = false
					break
				}
			}
		}
		if normal(a.Title) == normal(title) && sameArtists {
			if tr.AlbumId != nil && *tr.AlbumId == a.Id {
				return nil
			}
			id := a.Id
			tr.AlbumId = &id
			return nil
		}
	}
	artistID := ""
	if len(credits) > 0 {
		artistID = credits[0].ArtistId
	}
	id := "album_" + digest(raw(normal(title) + "\x00" + artistID))[:32]
	tr.AlbumId = &id
	put(q, storage.Albums, id, api.Album{Id: id, Title: title, Artists: credits, Revision: revision, TrackOrder: []string{}, TracksPageRef: pageReference("/albums/"+id+"/tracks", revision)})
	return nil
}
