package syncprotocol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type disposition struct {
	Hash, Status string
	Error        *api.ApiError
}

func sequenceKey(origin, sequence string) string {
	return "syncprotocol:sequence:" + digest([]string{origin, sequence})
}
func receiveKey(origin string) string { return "syncprotocol:receive:" + digest(origin) }
func (s *Service) authorise(snap repository.Snapshot, c application.Caller, ch api.SyncChange) error {
	if ch.OwnerDeviceId == s.options.HostDeviceID() {
		return apicore.PermissionDenied()
	}
	if ch.Provenance.OwnerDeviceId != ch.OwnerDeviceId || ch.Provenance.OriginDeviceId != ch.OriginDeviceId || ch.Provenance.OwnerRevision != ch.OwnerRevision || ch.Provenance.OriginSequence != ch.OriginSequence {
		return apicore.PermissionDenied()
	}
	if ch.Kind != "observation" && ch.OriginDeviceId != ch.OwnerDeviceId {
		return apicore.PermissionDenied()
	}
	if ch.OriginDeviceId == c.Principal.DeviceID {
		if ch.Kind == "observation" && !c.Principal.Scopes.Has("history.append") {
			return apicore.PermissionDenied()
		}
		return nil
	}
	p, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, c.Principal.DeviceID)
	if e != nil {
		return e
	}
	if !ok || p.DeviceId != c.Principal.DeviceID || !p.RelayAllowed || p.Authorisation == nil || !p.Authorisation.MayRelay || p.Authorisation.PeerDeviceId != p.DeviceId {
		return apicore.PermissionDenied()
	}
	a := p.Authorisation
	if ch.Kind == "observation" {
		if !contains(a.AllowedOriginIds, ch.OriginDeviceId) {
			return apicore.PermissionDenied()
		}
	} else if !contains(a.AllowedOwnerIds, ch.OwnerDeviceId) {
		return apicore.PermissionDenied()
	}
	return nil
}
func bodyHash(ch api.SyncChange) string {
	return digest([]any{ch.EntityId, ch.Kind, ch.OwnerDeviceId, ch.OwnerRevision, ch.OriginDeviceId, ch.OriginSequence, ch.PayloadHash})
}
func (s *Service) ImportSyncChanges(ctx context.Context, c application.Caller, r api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	if e := access(c, true); e != nil {
		return api.SyncImportResult{}, e
	}
	if len(r.Body.Changes) == 0 || len(r.Body.Changes) > 200 {
		return api.SyncImportResult{}, apicore.InvalidRequest()
	}
	return mutate(ctx, s, c, "importSyncChanges", r, func(snap repository.Snapshot, next string, q *repository.CommitRequest) (api.SyncImportResult, error) {
		out := api.SyncImportResult{Items: []api.SyncImportItemResult{}}
		states := map[string]receiveState{}
		for _, ch := range r.Body.Changes {
			item := api.SyncImportItemResult{ChangeId: ch.ChangeId, OriginSequence: ch.OriginSequence, Status: "applied"}
			hash := bodyHash(ch)
			reject := func(e error) {
				item.Status = "rejected"
				a, ok := e.(*apicore.APIError)
				if !ok {
					a = apicore.InternalError()
				}
				dto := a.ErrorDTO()
				item.Error = &dto
			}
			validSeq := validNumber(ch.OriginSequence) && numeric(ch.OriginSequence) > 0 && safePart(ch.OriginDeviceId)
			if !validSeq || !validNumber(ch.OwnerRevision) || numeric(ch.OwnerRevision) == 0 || !safePart(ch.OwnerDeviceId) || ch.EntityId == "" || ch.ChangeId == "" {
				return out, apicore.InvalidRequest()
			}
			state, ok := states[ch.OriginDeviceId]
			if !ok {
				stored, exists, e := receiptValue[receiveState](snap, q, receiveKey(ch.OriginDeviceId))
				if e != nil {
					return out, e
				}
				state = emptyState()
				if exists {
					state = stored
				}
			}
			// An observation's device sequence is a separate space from the origin's change-log
			// sequence. It has no disposition receipt and does not move the origin's received ranges;
			// applyObservation deduplicates it by observation identity.
			observation := ch.Kind == "observation"
			var prior disposition
			seen := false
			if !observation {
				var e error
				prior, seen, e = receiptValue[disposition](snap, q, sequenceKey(ch.OriginDeviceId, ch.OriginSequence))
				if e != nil {
					return out, e
				}
			}
			auth := s.authorise(snap, c, ch)
			if auth != nil {
				var apiErr *apicore.APIError
				if !errors.As(auth, &apiErr) || apiErr.Code != "permission_denied" {
					return out, failure(auth)
				}
			}
			actual, hashError := PayloadHash(ch.Payload)
			switch {
			case auth != nil:
				reject(auth)
			case hashError != nil || actual != ch.PayloadHash:
				reject(apicore.InvalidRequest())
			case seen:
				if prior.Hash != hash {
					reject(apicore.PreconditionFailed())
				} else if prior.Status == "rejected" {
					item.Status = "rejected"
					item.Error = prior.Error
				} else {
					item.Status = "duplicate"
				}
			default:
				status, e := s.apply(ctx, snap, q, c, ch)
				if e != nil {
					if a, ok := e.(*apicore.APIError); ok && (a.Code == "invalid_request" || a.Code == "permission_denied" || a.Code == "precondition_failed") {
						reject(e)
					} else {
						return out, e
					}
				} else {
					item.Status = api.SyncImportItemResultStatus(status)
				}
			}

			// A resend cannot change the first durable disposition of an origin sequence.
			if !observation && !seen && item.Status != "deferred" {
				one := []api.SequenceRange{{First: ch.OriginSequence, Last: ch.OriginSequence}}
				state.Received = mergeRanges(state.Received, one)
				if item.Status == "rejected" {
					state.Rejected = mergeRanges(state.Rejected, one)
				} else {
					state.Applied = mergeRanges(state.Applied, one)
				}
				storeReceipt(q, sequenceKey(ch.OriginDeviceId, ch.OriginSequence), disposition{Hash: hash, Status: string(item.Status), Error: item.Error})
			}
			states[ch.OriginDeviceId] = state
			out.Items = append(out.Items, item)
		}
		origins := []string{}
		for origin := range states {
			origins = append(origins, origin)
		}
		sort.Strings(origins)
		for _, origin := range origins {
			state := states[origin]
			storeReceipt(q, receiveKey(origin), state)
			put(q, storage.SyncAcks, origin, api.SyncAckRecord{PeerDeviceId: origin, AckedThroughSequence: decimal(rangePrefix(state.Received)), ReceivedRanges: mergeRanges(state.Received), UpdatedAt: s.options.Clock()})
		}
		origin := origins[0]
		if _, ok := states[c.Principal.DeviceID]; ok {
			origin = c.Principal.DeviceID
		}
		out.Ack = s.ack(origin, states[origin], s.cursor(c, "receive", origin, next, decimal(rangePrefix(states[origin].Received))))
		return out, nil
	})
}
func (s *Service) apply(ctx context.Context, snap repository.Snapshot, q *repository.CommitRequest, c application.Caller, ch api.SyncChange) (string, error) {
	kind, b, e := payloadValue(ch.Payload)
	if e != nil {
		return "", e
	}
	if ch.Kind == "tombstone" {
		kind, e = tombstoneKind(snap, q, ch)
		if e != nil {
			return "", e
		}
	} else if ch.Kind != "upsert" && ch.Kind != "observation" {
		return "", apicore.InvalidRequest()
	}
	if ch.Kind != "tombstone" && (entityID(kind, b) != ch.EntityId || (kind == "observation") != (ch.Kind == "observation")) {
		return "", apicore.InvalidRequest()
	}
	if ch.OriginDeviceId != c.Principal.DeviceID {
		ch.Provenance.RelayDeviceId = pointer(c.Principal.DeviceID)
	} else {
		ch.Provenance.RelayDeviceId = nil
	}
	if kind == "observation" {
		return s.applyObservation(snap, q, ch, b)
	}
	if kind == "" {
		return "", apicore.InvalidRequest()
	}
	col := entityCollections[kind]
	if kind != "track" {
		if _, collision := pendingGet(snap, q, storage.Tracks, provenanceKey(kind, ch.EntityId)); collision {
			return "", apicore.PermissionDenied()
		}
	}
	previous, exists, e := replica(snap, q, kind, ch.EntityId)
	if e != nil {
		return "", e
	}
	if exists && previous.OwnerDeviceId != ch.OwnerDeviceId {
		return "", apicore.PermissionDenied()
	}
	if !exists {
		if _, local := pendingGet(snap, q, col, ch.EntityId); local {
			return "", apicore.PermissionDenied()
		}
	}
	tomb, hasTomb := pendingGet(snap, q, storage.Tombstones, col+"/"+ch.EntityId)
	if hasTomb {
		var t api.TombstoneRecord
		if json.Unmarshal(tomb, &t) != nil {
			return "", apicore.InternalError()
		}
		owner := s.options.HostDeviceID()
		if t.OwnerDeviceId != nil {
			owner = *t.OwnerDeviceId
		}
		if owner != ch.OwnerDeviceId {
			return "", apicore.PermissionDenied()
		}
		if numeric(ch.OwnerRevision) <= numeric(t.Revision) {
			// A tombstone must also clear the stored tombstone's revision: accepting a
			// stale one would lower the barrier and let an older upsert resurrect the
			// entity. An equal-revision tombstone is the same deletion replayed.
			if ch.Kind == "tombstone" && numeric(ch.OwnerRevision) == numeric(t.Revision) {
				return "duplicate", nil
			}
			return "", apicore.PreconditionFailed()
		}
	}
	if exists {
		old, new := numeric(previous.OwnerRevision), numeric(ch.OwnerRevision)
		if new < old {
			return "", apicore.PreconditionFailed()
		}
		if new == old {
			if previous.Kind == "tombstone" && ch.Kind != "tombstone" {
				return "", apicore.PreconditionFailed()
			}
			if previous.PayloadHash == ch.PayloadHash && previous.Kind == ch.Kind {
				return "duplicate", nil
			}
			return "", apicore.PreconditionFailed()
		}
	}
	if ch.Kind == "tombstone" {
		put(q, storage.Tombstones, col+"/"+ch.EntityId, api.TombstoneRecord{Collection: col, EntityId: ch.EntityId, DeletedAt: s.options.Clock(), Revision: ch.OwnerRevision, OwnerDeviceId: pointer(ch.OwnerDeviceId)})
		remove(q, col, ch.EntityId)
	} else {
		switch kind {
		case "track":
			var value api.Track
			if json.Unmarshal(b, &value) != nil {
				return "", apicore.InvalidRequest()
			}
			// A remote availability projection never proves local media readiness.
			sourceKind, _ := value.Source.Discriminator()
			if _, local := pendingGet(snap, q, storage.FileLocators, ch.EntityId); !local && sourceKind == "file" {
				if src, err := value.Source.AsFileTrackSource(); err == nil {
					if src.AssetId == nil {
						src.AssetId = value.Availability.AssetId
					}
					if err = value.Source.FromFileTrackSource(src); err != nil {
						return "", apicore.InvalidRequest()
					}
					value.Availability.LocalAudio = false
					value.Availability.Playable = false
					value.Availability.State = "remote"
					value.Availability.RemoteDeviceIds = []string{ch.OriginDeviceId}
				}
			}
			put(q, col, ch.EntityId, value)
		case "album":
			var value api.Album
			if json.Unmarshal(b, &value) != nil {
				return "", apicore.InvalidRequest()
			}
			put(q, col, ch.EntityId, value)
		case "playlist":
			var value api.Playlist
			if json.Unmarshal(b, &value) != nil {
				return "", apicore.InvalidRequest()
			}
			entries, e := playlistEntriesOf(ch.Payload)
			if e != nil {
				return "", e
			}
			if len(entries) != value.EntryCount {
				return "", apicore.InvalidRequest()
			}
			for i, en := range entries {
				if en.Position != i {
					return "", apicore.InvalidRequest()
				}
			}
			// A playlist waits while its tracks are missing, or while it is too large for one payload.
			if len(entries) > maxPlaylistEntries {
				return "deferred", nil
			}
			for _, en := range entries {
				if _, ok := pendingGet(snap, q, storage.Tracks, en.TrackId); !ok {
					return "deferred", nil
				}
			}
			if e = replacePlaylist(snap, q, value, entries); e != nil {
				return "", e
			}
		}
	}
	if ch.ChangeId != "" {
		storeProvenance(q, kind, ch)
	}
	return "applied", nil
}
func (s *Service) applyObservation(snap repository.Snapshot, q *repository.CommitRequest, ch api.SyncChange, b []byte) (string, error) {
	var o api.PlayObservation
	if json.Unmarshal(b, &o) != nil || o.OriginDeviceId != ch.OriginDeviceId || o.DeviceSequence != ch.OriginSequence || o.ObservationId != ch.EntityId {
		return "", apicore.InvalidRequest()
	}
	// Check both identities, including observations written by playback/offline/migration.
	existing, ok := pendingGet(snap, q, storage.Observations, o.ObservationId)
	if ok {
		p, e := payload("observation", existing)
		if e != nil {
			return "", e
		}
		h, e := PayloadHash(p)
		if e != nil {
			return "", failure(e)
		}
		if h == ch.PayloadHash {
			return "duplicate", nil
		}
		return "", apicore.PreconditionFailed()
	}
	collision := false
	e := walk(snap, storage.Observations, func(v repository.Entity) error {
		var previous api.PlayObservation
		if json.Unmarshal(v.Value, &previous) != nil {
			return apicore.InternalError()
		}
		if previous.OriginDeviceId == o.OriginDeviceId && previous.DeviceSequence == o.DeviceSequence {
			collision = true
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	for _, v := range q.Entities {
		if v.Collection == storage.Observations && !v.Delete {
			var prev api.PlayObservation
			_ = json.Unmarshal(v.Value, &prev)
			if prev.OriginDeviceId == o.OriginDeviceId && prev.DeviceSequence == o.DeviceSequence {
				collision = true
			}
		}
	}
	if collision {
		return "", apicore.PreconditionFailed()
	}
	// The same logical occurrence can return under a fresh ObservationId and device
	// sequence (for example when an origin re-exports its history). The durable
	// receipts carry the occurrence identity for exactly this case; without this
	// check the play would be counted and appended a second time.
	identity := observationIdentity(o)
	seenIdentity := false
	e = walk(snap, storage.ObservationReceipts, func(v repository.Entity) error {
		var receipt api.ObservationReceiptRecord
		if json.Unmarshal(v.Value, &receipt) != nil {
			return apicore.InternalError()
		}
		if receipt.DedupKey == identity {
			seenIdentity = true
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	for _, v := range q.Entities {
		if v.Collection == storage.ObservationReceipts && !v.Delete {
			var receipt api.ObservationReceiptRecord
			_ = json.Unmarshal(v.Value, &receipt)
			if receipt.DedupKey == identity {
				seenIdentity = true
			}
		}
	}
	if seenIdentity {
		return "duplicate", nil
	}
	trackBytes, ok := pendingGet(snap, q, storage.Tracks, o.TrackId)
	if !ok {
		return "deferred", nil
	}
	var tr api.Track
	if json.Unmarshal(trackBytes, &tr) != nil {
		return "", apicore.InternalError()
	}
	stats := tr.Statistics
	if stats.PlayCount == "" {
		stats.PlayCount = "0"
	}
	if sb, ok := pendingGet(snap, q, storage.TrackStatistics, o.TrackId); ok && json.Unmarshal(sb, &stats) != nil {
		return "", apicore.InternalError()
	}
	if !validNumber(stats.PlayCount) || numeric(stats.PlayCount) == math.MaxUint64 {
		return "", apicore.InternalError()
	}
	stats.PlayCount = decimal(numeric(stats.PlayCount) + 1)
	if stats.LastPlayedAt == nil || o.OccurredAt.After(*stats.LastPlayedAt) {
		stats.LastPlayedAt = &o.OccurredAt
	}
	put(q, storage.Observations, o.ObservationId, o)
	put(q, storage.ObservationReceipts, fmt.Sprintf("%s/%020d", o.OriginDeviceId, numeric(o.DeviceSequence)), api.ObservationReceiptRecord{
		ObservationId: o.ObservationId, OriginDeviceId: o.OriginDeviceId, DeviceSequence: o.DeviceSequence,
		DedupKey: observationIdentity(o), AcceptedAt: s.options.Clock(), HistoryAppended: true,
	})
	q.Appends = append(q.Appends, repository.AppendRecord{Stream: storage.HistoryStream, Value: encoded(api.PlayHistoryEntry{Observation: o, CountContribution: "counted"})})
	put(q, storage.TrackStatistics, o.TrackId, stats)
	if ch.ChangeId != "" {
		storeProvenance(q, "observation", ch)
	}
	return "applied", nil
}

// This identity matches playback's shared observation receipts, including offline occurrence keys.
func observationIdentity(o api.PlayObservation) string {
	if o.EntryOccurrence != nil && o.PlaybackSessionId != nil && o.EntryId != nil {
		epoch := "0"
		if o.ExecutionEpoch != nil {
			epoch = *o.ExecutionEpoch
		}
		identity := []any{*o.PlaybackSessionId, epoch, *o.EntryId, *o.EntryOccurrence}
		if o.PlanId != nil {
			identity = append(identity, *o.PlanId)
		}
		return string(encoded(identity))
	}
	return "observation/" + o.ObservationId
}
