package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Revised plans use the edited play order as the base for both shuffle modes.
func planOrders(p api.OfflinePlaybackPlan, entries []api.OfflineManifestEntry) [2][]string {
	if p.BasePlanId != nil {
		order := []string{}
		for _, e := range entries {
			order = append(order, e.EntryId)
		}
		return [2][]string{order, slices.Clone(order)}
	}
	return ordersFor(p.PlanId, entries, &p.InitialState.EntryId)
}

type revisionReceipt struct {
	InputHash string
	Plan      api.OfflinePlaybackPlan
}

func revisionKey(c application.Caller) string {
	return "offline/revision/" + string(c.Principal.Kind) + "/" + c.Principal.DeviceID + "/" + c.RequestID
}
func successorKey(id string) string { return "offline/successor/" + id }
func revisionInputError(field, message string) error {
	e := apicore.InvalidRequest()
	e.Details = api.ValidationErrorDetails{Kind: "validation", Fields: []api.ValidationIssue{{Pointer: "/body/" + field, Message: message}}}
	return e
}
func revisionBase(p api.OfflinePlaybackPlan, r api.OfflinePlanRecord, b api.OfflinePlaybackPlanRevision) error {
	if r.State == "expired" || r.State == "retired" || r.State == "retiring" || p.PlanRevision != b.PlanRevision {
		return precondition("revision_base_unavailable")
	}
	return nil
}
func (s *Service) ReviseOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.ReviseOfflinePlaybackPlanRequest) (api.OfflinePlaybackPlan, error) {
	var zero api.OfflinePlaybackPlan
	for _, name := range []string{"library.read", "media.read", "playback.control"} {
		if e := scope(c, name); e != nil {
			return zero, e
		}
	}
	if s.options.Playback == nil || s.options.Assets == nil {
		return zero, unavailable("missingService")
	}
	if c.RequestID == "" || r.Body.PositionMs < 0 || r.Body.PositionMs > 9007199254740991 || len(r.Body.Edits) > 200 {
		return zero, apicore.InvalidRequest()
	}
	unlock := s.lock(r.Path.Id)
	defer unlock()
	// Canonicalise union objects without changing edit or track order.
	var input any
	if err := json.Unmarshal(encode(r), &input); err != nil {
		return zero, apicore.InvalidRequest()
	}
	digest := sha256.Sum256(encode(input))
	hash := hex.EncodeToString(digest[:])
	key := revisionKey(c)
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return zero, e
	}
	defer snap.Close()
	if old, ok, e := receipt[revisionReceipt](snap, key); e != nil {
		return zero, e
	} else if ok {
		if old.InputHash != hash {
			return zero, precondition("request_id_reused")
		}
		return old.Plan, nil
	}
	p, record, e := s.planAt(snap, r.Path.Id)
	if e != nil {
		return zero, e
	}
	if c.Principal.Kind == apicore.Device && c.Principal.DeviceID != p.TargetDeviceId {
		return zero, apicore.PermissionDenied()
	}
	if e = revisionBase(p, record, r.Body); e != nil {
		return zero, e
	}
	if _, ok, e := receipt[string](snap, successorKey(p.PlanId)); e != nil {
		return zero, e
	} else if ok {
		return zero, precondition("plan_already_revised")
	}
	entries, e := readPages[api.OfflineManifestEntry](snap, storage.OfflineManifestPages, p.PlanId, record.ManifestPages)
	if e != nil {
		return zero, e
	}
	orders := planOrders(p, entries)
	shuffle, repeat := p.InitialState.Shuffle, p.InitialState.Repeat
	mode := 0
	if shuffle {
		mode = 1
	}
	if r.Body.CurrentStateId != nil {
		i, currentShuffle, currentRepeat, err := parseStateID(*r.Body.CurrentStateId)
		if err != nil {
			return zero, revisionInputError("currentStateId", "Unknown device state")
		}
		mode = 0
		if currentShuffle {
			mode = 1
		}
		if i >= len(orders[mode]) || orders[mode][i] != r.Body.CurrentEntryId {
			return zero, revisionInputError("currentStateId", "Device state does not match current entry")
		}
		shuffle, repeat = currentShuffle, api.OfflineStateRepeat(currentRepeat)
	}

	byID := map[string]api.OfflineManifestEntry{}
	for _, v := range entries {
		byID[v.EntryId] = v
	}
	entries = nil
	for _, id := range orders[mode] {
		entries = append(entries, byID[id])
	}
	index := func(id string) int {
		return slices.IndexFunc(entries, func(v api.OfflineManifestEntry) bool { return v.EntryId == id })
	}
	if index(r.Body.CurrentEntryId) < 0 {
		return zero, revisionInputError("currentEntryId", "Unknown current entry")
	}
	// Resolve media outside the commit retry loop: media resolution may issue leases.
	snapshot, e := s.options.Playback.OfflineSnapshot(ctx, p.SessionId)
	if e != nil {
		return zero, e
	}
	sources := []api.QueueSource{}
	resolved := [][]string{}
	for _, edit := range r.Body.Edits {
		kind, err := edit.Discriminator()
		if err != nil {
			return zero, apicore.InvalidRequest()
		}
		switch kind {
		case "insertNext", "append":
			ins, err := edit.AsOfflinePlanInsert()
			if err != nil {
				return zero, apicore.InvalidRequest()
			}
			ids, err := s.options.Playback.OfflineSource(ctx, c, snap, ins.Source)
			if err != nil {
				return zero, err
			}
			sources = append(sources, ins.Source)
			resolved = append(resolved, ids)
			added := []api.OfflineManifestEntry{}
			for _, id := range ids {
				var entry api.OfflineManifestEntry
				var available bool
				if resolver, ok := s.options.Assets.(SnapshotAssetResolver); ok {
					entry, available, err = resolver.ResolveSnapshotAsset(ctx, c, id, p.EngineProfile, snapshot)
				} else {
					entry, available, err = s.options.Assets.ResolveAsset(ctx, c, id, p.EngineProfile)
				}
				if err != nil {
					return zero, err
				}
				if !available {
					return zero, unavailable("offline_asset_unavailable")
				}
				entry.EntryId = s.id("entry")
				entry.TrackId = id
				if entry.Processing.Equaliser.Bands == nil {
					entry.Processing.Equaliser.Bands = []api.EqualiserBand{}
				}
				added = append(added, entry)
			}
			at := len(entries)
			if kind == "insertNext" {
				at = index(r.Body.CurrentEntryId) + 1
			}
			entries = slices.Insert(entries, at, added...)
		case "move":
			move, err := edit.AsOfflinePlanMove()
			if err != nil {
				return zero, apicore.InvalidRequest()
			}
			at := index(move.EntryId)
			if at < 0 {
				return zero, revisionInputError("edits", "Unknown entry")
			}
			if move.BeforeEntryId != nil && *move.BeforeEntryId == move.EntryId {
				continue
			}
			entry := entries[at]
			entries = slices.Delete(entries, at, at+1)
			before := len(entries)
			if move.BeforeEntryId != nil {
				before = index(*move.BeforeEntryId)
				if before < 0 {
					return zero, revisionInputError("edits", "Unknown destination entry")
				}
			}
			entries = slices.Insert(entries, before, entry)
		case "remove":
			remove, err := edit.AsOfflinePlanRemove()
			if err != nil {
				return zero, apicore.InvalidRequest()
			}
			at := index(remove.EntryId)
			if at < 0 || remove.EntryId == r.Body.CurrentEntryId {
				return zero, revisionInputError("edits", "Cannot remove the current or an unknown entry")
			}
			entries = slices.Delete(entries, at, at+1)
		default:
			return zero, apicore.InvalidRequest()
		}
		if len(entries) > 1000 {
			return zero, maximum(uint64(len(entries)), 1000)
		}
	}
	received, _, e := receipt[map[string]api.AssetReceipt](snap, "offline/assets/"+p.PlanId)
	if e != nil {
		return zero, e
	}
	inherited := map[string]api.AssetReceipt{}
	missing := []string{}
	total := uint64(0)
	for i := range entries {
		entry := &entries[i]
		n, err := number(entry.ByteSize)
		if err != nil {
			return zero, err
		}
		sha, err := hex.DecodeString(entry.Sha256)
		if err != nil || len(sha) != 32 || entry.AssetId == "" || entry.RenditionId == "" {
			return zero, apicore.InvalidRequest()
		}
		if n > math.MaxUint64-total {
			return zero, maximum(math.MaxUint64, s.options.MaxOfflineBytes)
		}
		total += n
		entry.DownloadRequirement = "required"
		if a, ok := received[entry.AssetId]; ok && a.Sha256 == entry.Sha256 && a.ByteSize == entry.ByteSize {
			entry.DownloadRequirement = "cached"
			inherited[a.AssetId] = a
		} else if !slices.Contains(missing, entry.AssetId) {
			missing = append(missing, entry.AssetId)
		}
	}
	if total > s.options.MaxOfflineBytes {
		return zero, maximum(total, s.options.MaxOfflineBytes)
	}
	revised := p
	revised.BasePlanId = pointer(p.PlanId)
	revised.PlanId = s.id("plan")
	revised.PlanRevision = next(p.PlanRevision)
	revised.ExecutionEpoch = next(p.ExecutionEpoch)
	revised.EntryCount = len(entries)
	revised.CreatedAt = s.options.Clock()
	revised.QueueRevision = snapshot.Session.QueueRevision
	revised.InitialState.EntryId = r.Body.CurrentEntryId
	revised.InitialState.PositionSeconds = float64(r.Body.PositionMs) / 1000
	revised.InitialState.Shuffle = shuffle
	revised.InitialState.Repeat = repeat
	revised.InitialState.StateId = stateID(index(r.Body.CurrentEntryId), shuffle, string(repeat))
	h := sha256.New()
	for _, entry := range entries {
		h.Write(encode(entry))
		h.Write([]byte("\n"))
	}
	revised.ManifestHash = hex.EncodeToString(h.Sum(nil))
	revised.ManifestPageRef = api.PageRef{Resource: "/offline-playback-plans/" + revised.PlanId + "/entries", SnapshotRevision: revised.PlanRevision, Cursor: revised.PlanId}
	revised.TransitionPageRef = api.PageRef{Resource: "/offline-playback-plans/" + revised.PlanId + "/transitions", SnapshotRevision: revised.PlanRevision, Cursor: revised.PlanId}
	revised.TransferState = api.OfflinePlanTransferState{PlanId: revised.PlanId, Revision: revised.PlanRevision, State: "receiving", MissingAssetIds: missing}
	newRecord := api.OfflinePlanRecord{PlanId: revised.PlanId, State: "ready", ManifestPages: (len(entries) + 199) / 200}
	if len(missing) == 0 {
		revised.TransferState.State = "verified"
		newRecord.State = "verified"
		newRecord.AckedAt = pointer(s.options.Clock())
	}
	transitions := transitionsFor(planOrders(revised, entries))
	newRecord.TransitionPages = (len(transitions) + 199) / 200
	e = s.update(ctx, func(current repository.Snapshot, q *repository.CommitRequest) error {
		if old, ok, e := receipt[revisionReceipt](current, key); e != nil {
			return e
		} else if ok {
			if old.InputHash != hash {
				return precondition("request_id_reused")
			}
			revised = old.Plan
			return nil
		}
		base, record, e := s.planAt(current, p.PlanId)
		if e != nil {
			return e
		}
		if e = revisionBase(base, record, r.Body); e != nil {
			return e
		}
		if _, ok, e := receipt[string](current, successorKey(p.PlanId)); e != nil {
			return e
		} else if ok {
			return precondition("plan_already_revised")
		}
		for i, source := range sources {
			ids, e := s.options.Playback.OfflineSource(ctx, c, current, source)
			if e != nil {
				return e
			}
			if !slices.Equal(ids, resolved[i]) {
				return precondition("collection_changed")
			}
		}
		session, e := load[api.PlaybackSession](current, storage.PlaybackSessions, p.SessionId)
		if e != nil {
			return e
		}
		if session.State != "open" || session.AuthorityEpoch != p.AuthorityEpoch || session.TargetDeviceId != p.TargetDeviceId || (session.QueueRevision != p.QueueRevision && (session.OfflineExecution == nil || session.OfflineExecution.PlanId != p.PlanId)) {
			return precondition("stale_plan")
		}
		revised.QueueRevision = session.QueueRevision
		for i := 0; i < newRecord.ManifestPages; i++ {
			add(q, storage.OfflineManifestPages, pageID(revised.PlanId, i), api.OfflineManifestPageRecord{PlanId: revised.PlanId, PageIndex: i, Items: entries[i*200 : min((i+1)*200, len(entries))]})
		}
		for i := 0; i < newRecord.TransitionPages; i++ {
			add(q, storage.OfflineTransitionPages, pageID(revised.PlanId, i), api.OfflineTransitionPageRecord{PlanId: revised.PlanId, PageIndex: i, Items: transitions[i*200 : min((i+1)*200, len(transitions))]})
		}
		add(q, storage.OfflinePlans, revised.PlanId, revised)
		add(q, storage.OfflinePlanRecords, revised.PlanId, newRecord)
		q.Receipts = append(q.Receipts, repository.Receipt{Key: successorKey(p.PlanId), Response: encode(revised.PlanId)}, repository.Receipt{Key: key, Response: encode(revisionReceipt{hash, revised})}, repository.Receipt{Key: "offline/assets/" + revised.PlanId, Response: encode(inherited)})
		return nil
	})
	return revised, e
}
