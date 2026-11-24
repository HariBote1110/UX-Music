package syncprotocol

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var entityCollections = map[string]string{"track": storage.Tracks, "album": storage.Albums, "playlist": storage.Playlists, "observation": storage.Observations}
var collectionKinds = map[string]string{storage.Tracks: "track", storage.Albums: "album", storage.Playlists: "playlist", storage.Observations: "observation"}

// OriginalValue is the existing extensible storage slot until P3-C provides typed fields.
type replicaEnvelope struct {
	Change         api.SyncChange  `json:"change,omitempty"`
	SnapshotEntity *api.SyncEntity `json:"snapshotEntity,omitempty"`
}

func provenanceKey(kind, id string) string {
	if kind == "track" {
		return id
	}
	return kind + "/" + id
}
func pendingGet(snap repository.Snapshot, q *repository.CommitRequest, col, id string) ([]byte, bool) {
	if q != nil {
		for i := len(q.Entities) - 1; i >= 0; i-- {
			e := q.Entities[i]
			if e.Collection == col && e.ID == id {
				return e.Value, !e.Delete
			}
		}
	}
	return snap.Get(col, id)
}
func replica(snap repository.Snapshot, q *repository.CommitRequest, kind, id string) (api.SyncChange, bool, error) {
	b, ok := pendingGet(snap, q, storage.ReplicaProvenance, provenanceKey(kind, id))
	if !ok {
		return api.SyncChange{}, false, failure(snap.Err())
	}
	var p api.ReplicaProvenance
	if json.Unmarshal(b, &p) != nil {
		return api.SyncChange{}, false, apicore.InternalError()
	}
	var env replicaEnvelope
	if p.OriginalValue != nil {
		if json.Unmarshal(encoded(p.OriginalValue), &env) != nil {
			return api.SyncChange{}, false, apicore.InternalError()
		}
	}
	if env.Change.ChangeId != "" {
		if env.Change.EntityId != id {
			return api.SyncChange{}, false, apicore.PermissionDenied()
		}
		if env.Change.Payload != nil {
			storedKind, _, err := payloadValue(env.Change.Payload)
			if err != nil || storedKind != kind {
				return api.SyncChange{}, false, apicore.PermissionDenied()
			}
		}
	}
	if env.SnapshotEntity != nil {
		v := env.SnapshotEntity
		if v.EntityId != id || string(v.EntityType) != kind {
			return api.SyncChange{}, false, apicore.PermissionDenied()
		}
		h, err := PayloadHash(v.Payload)
		if err != nil {
			return api.SyncChange{}, false, failure(err)
		}
		changeKind := api.SyncChangeKind("upsert")
		if v.Deleted {
			changeKind = "tombstone"
		}
		return api.SyncChange{EntityId: id, OwnerDeviceId: v.OwnerDeviceId, OwnerRevision: v.OwnerRevision, Kind: changeKind, Payload: v.Payload, PayloadHash: h}, true, nil
	}
	return env.Change, env.Change.ChangeId != "", nil
}
func storeProvenance(q *repository.CommitRequest, kind string, ch api.SyncChange) {
	put(q, storage.ReplicaProvenance, provenanceKey(kind, ch.EntityId), api.ReplicaProvenance{OriginDeviceId: ch.OriginDeviceId, OriginTrackId: ch.EntityId, LastKnownDisplayName: ch.EntityId, OriginalValue: replicaEnvelope{Change: ch}})
}
func payload(kind string, b []byte) (*api.SyncEntityPayload, error) {
	var p api.SyncEntityPayload
	wrapper := append([]byte(`{"kind":`), encoded(kind)...)
	wrapper = append(wrapper, []byte(`,"value":`)...)
	wrapper = append(wrapper, b...)
	wrapper = append(wrapper, '}')
	if json.Unmarshal(wrapper, &p) != nil {
		return nil, apicore.InternalError()
	}
	return &p, nil
}
func payloadValue(p *api.SyncEntityPayload) (string, []byte, error) {
	if p == nil {
		return "", nil, nil
	}
	var v struct {
		Kind  string          `json:"kind"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(encoded(p), &v) != nil || entityCollections[v.Kind] == "" || len(v.Value) == 0 {
		return "", nil, apicore.InvalidRequest()
	}
	return v.Kind, v.Value, nil
}
func entityID(kind string, b []byte) string {
	var v struct {
		ID            string `json:"id"`
		ObservationID string `json:"observationId"`
	}
	_ = json.Unmarshal(b, &v)
	if kind == "observation" {
		return v.ObservationID
	}
	return v.ID
}
func entityRevision(b []byte, fallback string) string {
	var v struct {
		Revision string `json:"revision"`
	}
	_ = json.Unmarshal(b, &v)
	if validNumber(v.Revision) {
		return v.Revision
	}
	return fallback
}

// syncEntity builds a live entity for a snapshot. ok is false when the entity is left out.
func (s *Service) syncEntity(snap repository.Snapshot, kind, id string, b []byte) (api.SyncEntity, bool, error) {
	p, e := payloadFor(snap, kind, id, b)
	if errors.Is(e, errPlaylistTooLarge) {
		return api.SyncEntity{}, false, nil
	}
	if e != nil {
		return api.SyncEntity{}, false, e
	}
	owner, rev := s.options.HostDeviceID(), entityRevision(b, snap.Revision())
	ch, ok, e := replica(snap, nil, kind, id)
	if e != nil {
		return api.SyncEntity{}, false, e
	}
	if ok && ch.OwnerDeviceId != owner {
		owner, rev = ch.OwnerDeviceId, ch.OwnerRevision
	}
	return api.SyncEntity{EntityId: id, EntityType: api.SyncEntityEntityType(kind), OwnerDeviceId: owner, OwnerRevision: rev, Payload: p}, true, nil
}
func tombstoneKind(snap repository.Snapshot, q *repository.CommitRequest, ch api.SyncChange) (string, error) {
	if ch.Payload != nil {
		kind, _, e := payloadValue(ch.Payload)
		return kind, e
	}
	found := ""
	for _, kind := range []string{"track", "album", "playlist", "observation"} {
		_, ok := pendingGet(snap, q, entityCollections[kind], ch.EntityId)
		_, tomb := pendingGet(snap, q, storage.Tombstones, entityCollections[kind]+"/"+ch.EntityId)
		_, prov, e := replica(snap, q, kind, ch.EntityId)
		if e != nil {
			return "", e
		}
		if ok || tomb || prov {
			if found != "" {
				return "", apicore.InvalidRequest()
			}
			found = kind
		}
	}
	if found == "" {
		return "", apicore.InvalidRequest()
	}
	return found, nil
}
func (s *Service) changeFromLog(snap repository.Snapshot, entry repository.ChangeLogEntry) (api.SyncChange, bool, error) {
	kind := collectionKinds[entry.Collection]
	id := entry.ID
	deleted := entry.Delete
	value := entry.Value
	if entry.Collection == storage.PlaylistEntries {
		return api.SyncChange{}, false, nil
	}
	if entry.Collection == storage.Tombstones {
		if entry.Delete {
			return api.SyncChange{}, false, nil
		}
		var t api.TombstoneRecord
		if json.Unmarshal(value, &t) != nil {
			return api.SyncChange{}, false, apicore.InternalError()
		}
		kind = collectionKinds[t.Collection]
		id = t.EntityId
		deleted = true
	}
	if kind == "" {
		return api.SyncChange{}, false, nil
	}
	var e error
	ch := api.SyncChange{ChangeId: "chg_" + entry.Sequence, EntityId: id, OriginDeviceId: s.options.HostDeviceID(), OriginSequence: entry.Sequence, OwnerDeviceId: s.options.HostDeviceID(), OwnerRevision: entityRevision(value, snap.Revision()), Kind: "upsert"}
	if deleted {
		ch.Kind = "tombstone"
		if entry.Collection == storage.Tombstones {
			var t api.TombstoneRecord
			_ = json.Unmarshal(value, &t)
			ch.OwnerRevision = t.Revision
			if t.OwnerDeviceId != nil {
				ch.OwnerDeviceId = *t.OwnerDeviceId
			}
		}
	} else {
		ch.Payload, e = payloadFor(snap, kind, id, value)
		if errors.Is(e, errPlaylistTooLarge) {
			return api.SyncChange{}, false, nil
		}
		if e != nil {
			return ch, false, e
		}
		if kind == "observation" {
			ch.Kind = "observation"
			var o api.PlayObservation
			if json.Unmarshal(value, &o) != nil {
				return ch, false, apicore.InternalError()
			}
			ch.OriginDeviceId = o.OriginDeviceId
			ch.OriginSequence = o.DeviceSequence
		}
	}
	ch.PayloadHash, e = PayloadHash(ch.Payload)
	ch.Provenance = api.Provenance{OwnerDeviceId: ch.OwnerDeviceId, OwnerRevision: ch.OwnerRevision, OriginDeviceId: ch.OriginDeviceId, OriginSequence: ch.OriginSequence}
	return ch, true, failure(e)
}
func contains(v []string, x string) bool {
	for _, s := range v {
		if s == x {
			return true
		}
	}
	return false
}
func safePart(v string) bool { return v != "" && !strings.ContainsAny(v, "/\x00") }

// maxPlaylistEntries is the most entries one playlist payload carries (the contract's maxItems).
const maxPlaylistEntries = 5000

// errPlaylistTooLarge marks a playlist that cannot be sent in one payload. Its entity is left out of
// snapshots and change feeds, so one large playlist does not stop everything else from syncing.
var errPlaylistTooLarge = errors.New("playlist exceeds the entry limit")

type playlistRow struct {
	key   string
	entry api.PlaylistEntry
}

// listEntities reads every entity of a collection, page by page.
func listEntities(snap repository.Snapshot, collection string) ([]repository.Entity, error) {
	out := []repository.Entity{}
	after := ""
	for {
		page, next := snap.List(collection, repository.ListOptions{After: after, Limit: 200})
		out = append(out, page...)
		if e := snap.Err(); e != nil {
			return nil, failure(e)
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
}

// playlistRows returns a playlist's stored entries in position order. An entry belongs to a playlist
// when its storage key is under the playlist's ID, or when a migration mapping names that playlist,
// which is the rule the playlist service applies when it reads entries. Pending entry changes in q
// are overlaid on the snapshot, so a second replacement in the same commit sees the first one's rows.
func playlistRows(snap repository.Snapshot, q *repository.CommitRequest, id string) ([]playlistRow, error) {
	mappings, err := listEntities(snap, storage.MigrationIDMappings)
	if err != nil {
		return nil, err
	}
	parents := map[string]string{}
	for _, m := range mappings {
		var v api.MigrationIdMapping
		if json.Unmarshal(m.Value, &v) != nil {
			return nil, apicore.InternalError()
		}
		if v.Kind == "playlistEntryParent" {
			parents[v.LegacyKey] = v.NewId
		}
	}
	rows, err := listEntities(snap, storage.PlaylistEntries)
	if err != nil {
		return nil, err
	}
	byKey := map[string]repository.Entity{}
	order := []string{}
	for _, r := range rows {
		byKey[r.ID] = r
		order = append(order, r.ID)
	}
	if q != nil {
		for _, change := range q.Entities {
			if change.Collection != storage.PlaylistEntries {
				continue
			}
			if change.Delete {
				if _, ok := byKey[change.ID]; ok {
					delete(byKey, change.ID)
					for i, key := range order {
						if key == change.ID {
							order = append(order[:i], order[i+1:]...)
							break
						}
					}
				}
				continue
			}
			if _, ok := byKey[change.ID]; !ok {
				order = append(order, change.ID)
			}
			byKey[change.ID] = repository.Entity{ID: change.ID, Value: change.Value}
		}
	}
	out := []playlistRow{}
	for _, key := range order {
		r := byKey[key]
		var e api.PlaylistEntry
		if json.Unmarshal(r.Value, &e) != nil {
			return nil, apicore.InternalError()
		}
		if strings.HasPrefix(r.ID, id+"/") || parents[e.EntryId] == id {
			out = append(out, playlistRow{key: r.ID, entry: e})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].entry, out[j].entry
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.EntryId < b.EntryId
	})
	return out, nil
}

// payloadFor builds a sync payload. A playlist payload carries its entries, read from the store.
func payloadFor(snap repository.Snapshot, kind, id string, b []byte) (*api.SyncEntityPayload, error) {
	if kind != "playlist" {
		return payload(kind, b)
	}
	rows, err := playlistRows(snap, nil, id)
	if err != nil {
		return nil, err
	}
	if len(rows) > maxPlaylistEntries {
		return nil, errPlaylistTooLarge
	}
	entries := make([]api.PlaylistEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, r.entry)
	}
	wrapper, err := json.Marshal(struct {
		Kind    string              `json:"kind"`
		Value   json.RawMessage     `json:"value"`
		Entries []api.PlaylistEntry `json:"entries"`
	}{Kind: kind, Value: b, Entries: entries})
	if err != nil {
		return nil, apicore.InternalError()
	}
	var p api.SyncEntityPayload
	if json.Unmarshal(wrapper, &p) != nil {
		return nil, apicore.InternalError()
	}
	return &p, nil
}

// playlistEntriesOf reads the entries a received playlist payload carries.
func playlistEntriesOf(p *api.SyncEntityPayload) ([]api.PlaylistEntry, error) {
	var v struct {
		Entries []api.PlaylistEntry `json:"entries"`
	}
	if p == nil || json.Unmarshal(encoded(p), &v) != nil || v.Entries == nil {
		return nil, apicore.InvalidRequest()
	}
	return v.Entries, nil
}

// replacePlaylist stores a received playlist with exactly the given entries, in the same commit.
// An entry keeps its ID when the ID is already under the playlist; otherwise it is placed under it,
// so that the playlist service finds it.
func replacePlaylist(snap repository.Snapshot, q *repository.CommitRequest, value api.Playlist, entries []api.PlaylistEntry) error {
	keep := map[string]bool{}
	for _, en := range entries {
		key := en.EntryId
		if !strings.HasPrefix(key, value.Id+"/") {
			key = value.Id + "/" + en.EntryId
		}
		keep[key] = true
		put(q, storage.PlaylistEntries, key, en)
	}
	old, err := playlistRows(snap, q, value.Id)
	if err != nil {
		return err
	}
	for _, row := range old {
		if !keep[row.key] {
			remove(q, storage.PlaylistEntries, row.key)
		}
	}
	put(q, storage.Playlists, value.Id, value)
	return nil
}
