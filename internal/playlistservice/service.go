// Package playlistservice owns playlist mutations and deterministic recommendations.
package playlistservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// TrackLookup reads through the request snapshot, preserving a single revision.
type TrackLookup interface {
	LookupTrack(context.Context, repository.Snapshot, api.TrackId) (api.Track, error)
	LookupAlbum(context.Context, repository.Snapshot, api.AlbumId) (api.Album, error)
}
type Options struct {
	Repository repository.Repository
	Clock      func() time.Time
	Tracks     TrackLookup
}
type Service struct {
	options   Options
	cursorKey [32]byte
}

var _ application.PlaylistService = (*Service)(nil)

func New(options Options) *Service {
	if options.Clock == nil {
		options.Clock = time.Now
	}
	s := &Service{options: options}
	if _, err := rand.Read(s.cursorKey[:]); err != nil {
		panic(err)
	}
	return s
}
func encoded(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}
func pointer[T any](v T) *T { return &v }
func failure(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *apicore.APIError
	if errors.As(err, &apiErr) {
		return apiErr
	}
	if errors.Is(err, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func authenticated(c application.Caller) error {
	if c.Principal.Kind != apicore.Local && c.Principal.Kind != apicore.Device {
		return apicore.Unauthenticated()
	}
	return nil
}
func read[T any](snap repository.Snapshot, collection, id string) (T, error) {
	var v T
	raw, ok := snap.Get(collection, id)
	if err := snap.Err(); err != nil {
		return v, failure(err)
	}
	if !ok {
		return v, apicore.NotFound()
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, failure(err)
	}
	return v, nil
}
func entities(snap repository.Snapshot, collection string) ([]repository.Entity, error) {
	out := []repository.Entity{}
	after := ""
	for {
		page, next := snap.List(collection, repository.ListOptions{After: after, Limit: 200})
		out = append(out, page...)
		if next == "" {
			break
		}
		after = next
	}
	return out, failure(snap.Err())
}
func all[T any](snap repository.Snapshot, collection string) ([]T, error) {
	es, err := entities(snap, collection)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(es))
	for _, e := range es {
		var v T
		if err = json.Unmarshal(e.Value, &v); err != nil {
			return nil, failure(err)
		}
		out = append(out, v)
	}
	return out, nil
}
func nextRevision(revision string) (string, error) {
	n, err := strconv.ParseUint(revision, 10, 64)
	if err != nil || n == math.MaxUint64 {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func conflict(current string) *apicore.APIError {
	err := apicore.RevisionConflict()
	err.CurrentRevision = current
	return err
}
func precondition(current string) *apicore.APIError {
	err := apicore.PreconditionFailed()
	err.CurrentRevision = current
	return err
}
func (s *Service) track(ctx context.Context, snap repository.Snapshot, id string) (api.Track, error) {
	if s.options.Tracks != nil {
		return s.options.Tracks.LookupTrack(ctx, snap, id)
	}
	return read[api.Track](snap, storage.Tracks, id)
}
func (s *Service) album(ctx context.Context, snap repository.Snapshot, id string) (api.Album, error) {
	if s.options.Tracks != nil {
		return s.options.Tracks.LookupAlbum(ctx, snap, id)
	}
	return read[api.Album](snap, storage.Albums, id)
}

type storedReceipt struct {
	Hash   string
	Result json.RawMessage
}
type transaction struct {
	snap     repository.Snapshot
	changes  []repository.EntityChange
	revision string
}

func (tx *transaction) put(collection, id string, value any) {
	tx.changes = append(tx.changes, repository.EntityChange{Collection: collection, ID: id, Value: encoded(value)})
}
func (tx *transaction) delete(collection, id string) {
	tx.changes = append(tx.changes, repository.EntityChange{Collection: collection, ID: id, Delete: true})
}
func mutate[T any](ctx context.Context, s *Service, caller application.Caller, operation string, input any, apply func(*transaction) (T, error)) (T, error) {
	var zero T
	if err := authenticated(caller); err != nil {
		return zero, err
	}
	if caller.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	digest := sha256.Sum256(encoded(input))
	hash := hex.EncodeToString(digest[:])
	keyDigest := sha256.Sum256(encoded([]string{string(caller.Principal.Kind), caller.Principal.DeviceID, caller.Principal.CredentialGeneration, operation, caller.RequestID}))
	key := "playlist:" + hex.EncodeToString(keyDigest[:])
	for {
		if err := ctx.Err(); err != nil {
			return zero, failure(err)
		}
		snap, err := s.options.Repository.Snapshot(ctx)
		if err != nil {
			return zero, failure(err)
		}
		receipt, ok := snap.Receipt(key)
		if err = snap.Err(); err != nil {
			snap.Close()
			return zero, failure(err)
		}
		if ok {
			snap.Close()
			var stored storedReceipt
			if err = json.Unmarshal(receipt.Response, &stored); err != nil {
				return zero, failure(err)
			}
			if stored.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			var result T
			if err = json.Unmarshal(stored.Result, &result); err != nil {
				return zero, failure(err)
			}
			return result, nil
		}
		revision, err := nextRevision(snap.Revision())
		if err != nil {
			snap.Close()
			return zero, err
		}
		tx := &transaction{snap: snap, revision: revision}
		result, err := apply(tx)
		if err == nil {
			err = failure(snap.Err())
		}
		expected := snap.Revision()
		snap.Close()
		if err != nil {
			return zero, failure(err)
		}
		logs := make([]repository.ChangeLogEntry, 0, len(tx.changes))
		for _, change := range tx.changes {
			logs = append(logs, repository.ChangeLogEntry{Collection: change.Collection, ID: change.ID, Value: change.Value, Delete: change.Delete})
		}
		_, err = s.options.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: expected, Entities: tx.changes, ChangeLog: logs, Receipts: []repository.Receipt{{Key: key, Response: encoded(storedReceipt{Hash: hash, Result: encoded(result)})}}})
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			return zero, failure(err)
		}
		return result, nil
	}
}
func permanentID() string {
	var v [16]byte
	if _, err := rand.Read(v[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(v[:])
}
func (s *Service) project(caller application.Caller, p api.Playlist) api.Playlist {
	resource := "playlists/" + p.Id + "/entries"
	p.EntriesPageRef = api.PageRef{Resource: resource, SnapshotRevision: p.Revision, Cursor: s.cursor(caller, resource, p.Revision, "", 0)}
	return p
}
func (s *Service) current(tx *transaction, id, expected string) (api.Playlist, error) {
	p, err := read[api.Playlist](tx.snap, storage.Playlists, id)
	if err != nil {
		return p, err
	}
	if p.Revision != expected {
		return p, conflict(p.Revision)
	}
	return p, nil
}
func (s *Service) save(tx *transaction, caller application.Caller, p api.Playlist) api.Playlist {
	p.Revision = tx.revision
	p = s.project(caller, p)
	tx.put(storage.Playlists, p.Id, p)
	return p
}
func (s *Service) CreatePlaylist(ctx context.Context, c application.Caller, r api.CreatePlaylistRequest) (api.Playlist, error) {
	return mutate(ctx, s, c, "createPlaylist", r, func(tx *transaction) (api.Playlist, error) {
		return s.save(tx, c, api.Playlist{Id: permanentID(), Title: r.Body.Title}), nil
	})
}
func (s *Service) UpdatePlaylist(ctx context.Context, c application.Caller, r api.UpdatePlaylistRequest) (api.Playlist, error) {
	return mutate(ctx, s, c, "updatePlaylist", r, func(tx *transaction) (api.Playlist, error) {
		p, err := s.current(tx, r.Path.Id, r.Body.ExpectedRevision)
		if err != nil {
			return p, err
		}
		if r.Body.Title != nil {
			var patch struct {
				Kind  string
				Value *string
			}
			if json.Unmarshal(encoded(r.Body.Title), &patch) != nil {
				return p, apicore.InvalidRequest()
			}
			switch patch.Kind {
			case "clear":
				p.Title = ""
			case "set":
				if patch.Value == nil {
					return p, apicore.InvalidRequest()
				}
				p.Title = *patch.Value
			default:
				return p, apicore.InvalidRequest()
			}
		}
		return s.save(tx, c, p), nil
	})
}
func (s *Service) DeletePlaylist(ctx context.Context, c application.Caller, r api.DeletePlaylistRequest) (api.MutationReceipt, error) {
	return mutate(ctx, s, c, "deletePlaylist", r, func(tx *transaction) (api.MutationReceipt, error) {
		var out api.MutationReceipt
		_, err := s.current(tx, r.Path.Id, r.Body.ExpectedRevision)
		if err != nil {
			return out, err
		}
		entries, err := playlistEntries(tx.snap, r.Path.Id)
		if err != nil {
			return out, err
		}
		for _, entry := range entries {
			tx.delete(storage.PlaylistEntries, entry.key)
		}
		tx.delete(storage.Playlists, r.Path.Id)
		return api.MutationReceipt{AcceptedRevision: tx.revision, CommitId: tx.revision, RequestId: c.RequestID}, nil
	})
}
func (s *Service) AddPlaylistEntries(ctx context.Context, c application.Caller, r api.AddPlaylistEntriesRequest) (api.Playlist, error) {
	return mutate(ctx, s, c, "addPlaylistEntries", r, func(tx *transaction) (api.Playlist, error) {
		p, err := s.current(tx, r.Path.Id, r.Body.ExpectedRevision)
		if err != nil {
			return p, err
		}
		ids, err := s.resolveSource(ctx, c, tx.snap, r.Body.Source)
		if err != nil {
			return p, err
		}
		if len(ids) > 5000 {
			return p, apicore.InvalidRequest()
		}
		unknown := []string{}
		for _, id := range ids {
			_, e := s.track(ctx, tx.snap, id)
			if e != nil {
				var ae *apicore.APIError
				if errors.As(e, &ae) && ae.Code == "not_found" {
					unknown = append(unknown, id)
				} else {
					return p, failure(e)
				}
			}
		}
		if len(unknown) > 0 {
			e := apicore.InvalidRequest()
			e.Message = "Unknown track IDs: " + strings.Join(unknown, ", ")
			e.Details = api.ValidationErrorDetails{Kind: "validation", Fields: []api.ValidationIssue{{Pointer: "/body/source", Message: e.Message}}}
			return p, e
		}
		entries, err := playlistEntries(tx.snap, p.Id)
		if err != nil {
			return p, err
		}
		for i, id := range ids {
			entry := api.PlaylistEntry{EntryId: p.Id + "/" + permanentID(), TrackId: id, Position: len(entries) + i}
			tx.put(storage.PlaylistEntries, entry.EntryId, entry)
		}
		p.EntryCount = len(entries) + len(ids)
		return s.save(tx, c, p), nil
	})
}
func (s *Service) RemovePlaylistEntry(ctx context.Context, c application.Caller, r api.RemovePlaylistEntryRequest) (api.Playlist, error) {
	return mutate(ctx, s, c, "removePlaylistEntry", r, func(tx *transaction) (api.Playlist, error) {
		p, err := s.current(tx, r.Path.Id, r.Body.ExpectedRevision)
		if err != nil {
			return p, err
		}
		entries, err := playlistEntries(tx.snap, p.Id)
		if err != nil {
			return p, err
		}
		found := false
		position := 0
		for _, entry := range entries {
			if entry.value.EntryId == r.Path.EntryId {
				tx.delete(storage.PlaylistEntries, entry.key)
				found = true
				continue
			}
			if entry.value.Position != position {
				entry.value.Position = position
				tx.put(storage.PlaylistEntries, entry.key, entry.value)
			}
			position++
		}
		if !found {
			return p, apicore.NotFound()
		}
		p.EntryCount = position
		return s.save(tx, c, p), nil
	})
}
func (s *Service) SetPlaylistEntryOrder(ctx context.Context, c application.Caller, r api.SetPlaylistEntryOrderRequest) (api.Playlist, error) {
	return mutate(ctx, s, c, "setPlaylistEntryOrder", r, func(tx *transaction) (api.Playlist, error) {
		p, err := s.current(tx, r.Path.Id, r.Body.ExpectedRevision)
		if err != nil {
			return p, err
		}
		entries, err := playlistEntries(tx.snap, p.Id)
		if err != nil {
			return p, err
		}
		if len(r.Body.EntryIds) != len(entries) || len(r.Body.EntryIds) > 100000 {
			return p, apicore.InvalidRequest()
		}
		byID := map[string]storedEntry{}
		for _, entry := range entries {
			byID[entry.value.EntryId] = entry
		}
		for i, id := range r.Body.EntryIds {
			entry, ok := byID[id]
			if !ok {
				return p, apicore.InvalidRequest()
			}
			delete(byID, id)
			entry.value.Position = i
			tx.put(storage.PlaylistEntries, entry.key, entry.value)
		}
		return s.save(tx, c, p), nil
	})
}
