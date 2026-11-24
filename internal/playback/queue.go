package playback

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand"
	"slices"
	"sort"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

func (t *transaction) queueSnapshot() api.QueueSnapshot {
	return api.QueueSnapshot{SessionId: t.session.SessionId, QueueRevision: t.queue.QueueRevision, CurrentEntryId: t.queue.CurrentEntryId, Policy: t.queue.Policy, TotalEntries: len(t.queue.Entries), FirstPageRef: t.c.pageRef(t.caller, "queue/"+t.session.SessionId, t.queue.QueueRevision)}
}
func (t *transaction) queueUpdated() {
	t.queue.QueueRevision = increment(t.queue.QueueRevision)
	t.session.QueueRevision = t.queue.QueueRevision
	t.session.ResolvedPolicy = t.queue.Policy
	t.queueChanged = true
	t.topics["queue"] = true
	t.topics["playback"] = true
}
func (t *transaction) mint(tracks []string) []api.QueueEntry {
	es := make([]api.QueueEntry, len(tracks))
	for i, track := range tracks {
		t.queue.NextEntryOrdinal++
		es[i] = api.QueueEntry{EntryId: fmt.Sprintf("qe_%s_%d", strings.TrimPrefix(t.session.SessionId, "ps_"), t.queue.NextEntryOrdinal), TrackId: track}
	}
	return es
}
func (t *transaction) validateTracks(ids []string) error {
	unknown := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		_, ok := t.snap.Get(storage.Tracks, id)
		if !ok && len(unknown) < 20 {
			unknown = append(unknown, id)
		}
	}
	if err := t.snap.Err(); err != nil {
		return err
	}
	if len(unknown) > 0 {
		e := apicore.InvalidRequest()
		issues := []api.ValidationIssue{}
		for _, id := range unknown {
			issues = append(issues, api.ValidationIssue{Pointer: "/body/source/trackIds", Message: "Unknown track: " + id})
		}
		e.Details = api.ValidationErrorDetails{Kind: "validation", Fields: issues}
		return e
	}
	return nil
}
func (t *transaction) source(src api.QueueSource) ([]string, error) {
	kind, err := src.Discriminator()
	if err != nil {
		return nil, apicore.InvalidRequest()
	}
	if kind == "inlineTrackIds" {
		inline, err := src.AsInlineTrackIds()
		if err != nil {
			return nil, apicore.InvalidRequest()
		}
		if len(inline.TrackIds) > 5000 {
			return nil, maximum(len(inline.TrackIds), 5000)
		}
		return inline.TrackIds, nil
	}
	ref, err := src.AsCollectionRef()
	if err != nil {
		return nil, apicore.InvalidRequest()
	}
	switch ref.Kind {
	case "album":
		if ref.Id == nil {
			return nil, apicore.InvalidRequest()
		}
		album, ok, err := read[api.Album](t.snap, storage.Albums, *ref.Id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, apicore.NotFound()
		}
		if album.Revision != ref.Revision {
			return nil, precondition(album.Revision, "collection_changed")
		}
		return album.TrackOrder, nil
	case "playlist":
		if ref.Id == nil {
			return nil, apicore.InvalidRequest()
		}
		playlist, ok, err := read[api.Playlist](t.snap, storage.Playlists, *ref.Id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, apicore.NotFound()
		}
		if playlist.Revision != ref.Revision {
			return nil, precondition(playlist.Revision, "collection_changed")
		}
		entries, err := all[api.PlaylistEntry](t.snap, storage.PlaylistEntries)
		if err != nil {
			return nil, err
		}
		mappings, err := all[api.MigrationIdMapping](t.snap, storage.MigrationIDMappings)
		if err != nil {
			return nil, err
		}
		parents := map[string]string{}
		for _, m := range mappings {
			// Migration stores the mapping as Kind "playlistEntryParent" with the bare entry ID as LegacyKey.
			if m.Kind == "playlistEntryParent" {
				parents[m.LegacyKey] = m.NewId
			}
		}
		selected := []api.PlaylistEntry{}
		for _, e := range entries {
			if parents[e.EntryId] == *ref.Id || strings.HasPrefix(e.EntryId, *ref.Id+"/") {
				selected = append(selected, e)
			}
		}
		sort.Slice(selected, func(i, j int) bool {
			if selected[i].Position == selected[j].Position {
				return selected[i].EntryId < selected[j].EntryId
			}
			return selected[i].Position < selected[j].Position
		})
		if len(selected) != playlist.EntryCount {
			return nil, precondition(playlist.Revision, "playlist_membership_unavailable")
		}
		ids := make([]string, len(selected))
		for i, e := range selected {
			ids[i] = e.TrackId
		}
		return ids, nil
	case "recommendation", "libraryQuery":
		if t.c.options.Collections == nil {
			return nil, missing()
		}
		if ref.Kind == "recommendation" && ref.Id == nil || ref.Kind == "libraryQuery" && ref.Query == nil {
			return nil, apicore.InvalidRequest()
		}
		return t.c.options.Collections.ResolveCollection(t.ctx, t.caller, ref)
	default:
		return nil, apicore.InvalidRequest()
	}
}
func (t *transaction) order() {
	t.queue.PlayOrder = make([]string, len(t.queue.Entries))
	for i := range t.queue.Entries {
		t.queue.Entries[i].Position = i
		t.queue.PlayOrder[i] = t.queue.Entries[i].EntryId
	}
	if !t.queue.Policy.Shuffle {
		return
	}
	if t.queue.ShuffleSeed == nil {
		t.queue.ShuffleSeed = ptr(t.c.id("shuffle"))
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(*t.queue.ShuffleSeed))
	r := rand.New(rand.NewSource(int64(h.Sum64())))
	r.Shuffle(len(t.queue.PlayOrder), func(i, j int) {
		t.queue.PlayOrder[i], t.queue.PlayOrder[j] = t.queue.PlayOrder[j], t.queue.PlayOrder[i]
	})
	if t.queue.CurrentEntryId != nil {
		if i := slices.Index(t.queue.PlayOrder, *t.queue.CurrentEntryId); i >= 0 {
			v := t.queue.PlayOrder[i]
			copy(t.queue.PlayOrder[1:i+1], t.queue.PlayOrder[:i])
			t.queue.PlayOrder[0] = v
		}
	}
}
func (c *Core) ReplaceQueue(ctx context.Context, caller application.Caller, r api.ReplaceQueueRequest) (api.QueueSnapshot, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.QueueSnapshot{}, err
	}
	return mutate(ctx, c, caller, "replaceQueue", "", r.Path.Id, r.Body.ExpectedRevision, false, func(t *transaction) (api.QueueSnapshot, error) {
		ids, err := t.source(r.Body.Source)
		if err != nil {
			return api.QueueSnapshot{}, err
		}
		if len(ids) > 100000 {
			return api.QueueSnapshot{}, maximum(len(ids), 100000)
		}
		if err = t.validateTracks(ids); err != nil {
			return api.QueueSnapshot{}, err
		}
		start := 0
		if r.Body.StartTrackIndex != nil {
			start = *r.Body.StartTrackIndex
		}
		if start < 0 || (len(ids) > 0 && start >= len(ids)) || (len(ids) == 0 && start != 0) {
			return api.QueueSnapshot{}, apicore.InvalidRequest()
		}
		playing := t.session.Phase == "playing" || t.session.Phase == "preparing"
		if playing {
			t.emitKind("stop")
		}
		t.queue.Entries = t.mint(ids)
		t.queue.Source = &r.Body.Source
		t.queue.CurrentEntryId = nil
		t.runtime.CurrentEntryId = nil
		t.runtime.PreparedEntryId = nil
		t.runtime.PositionSeconds = 0
		t.positionSampled = true
		if len(ids) > 0 {
			t.queue.CurrentEntryId = ptr(t.queue.Entries[start].EntryId)
			t.runtime.CurrentEntryId = t.queue.CurrentEntryId
		}
		if kind, _ := r.Body.Source.Discriminator(); kind != "inlineTrackIds" {
			ref, err := r.Body.Source.AsCollectionRef()
			if err != nil {
				return api.QueueSnapshot{}, apicore.InvalidRequest()
			}
			if err := t.applyCollectionShuffle(ref); err != nil {
				return api.QueueSnapshot{}, err
			}
		}
		t.order()
		t.queueUpdated()
		if playing {
			if err = t.startCurrent(); err != nil {
				return api.QueueSnapshot{}, err
			}
		}
		return t.queueSnapshot(), nil
	})
}
func applyPolicy(policy *api.QueuePolicy, patch api.QueuePolicyPatch) error {
	for _, v := range []struct {
		p   *api.BooleanPatch
		dst *bool
	}{{patch.Shuffle, &policy.Shuffle}, {patch.Analysed, &policy.Analysed}} {
		if v.p != nil {
			var a struct {
				Action string `json:"kind"`
				Value  bool   `json:"value"`
			}
			if json.Unmarshal(bytes(v.p), &a) != nil {
				return apicore.InvalidRequest()
			}
			switch a.Action {
			case "set":
				*v.dst = a.Value
			case "clear":
				*v.dst = false
			default:
				return apicore.InvalidRequest()
			}
		}
	}
	if patch.Repeat != nil {
		var a struct {
			Action string                `json:"kind"`
			Value  api.QueuePolicyRepeat `json:"value"`
		}
		if json.Unmarshal(bytes(patch.Repeat), &a) != nil {
			return apicore.InvalidRequest()
		}
		switch a.Action {
		case "set":
			if a.Value != "off" && a.Value != "all" && a.Value != "one" {
				return apicore.InvalidRequest()
			}
			policy.Repeat = a.Value
		case "clear":
			policy.Repeat = "off"
		default:
			return apicore.InvalidRequest()
		}
	}
	return nil
}
func (c *Core) SetQueuePolicy(ctx context.Context, caller application.Caller, r api.SetQueuePolicyRequest) (api.QueueSnapshot, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.QueueSnapshot{}, err
	}
	return mutate(ctx, c, caller, "setQueuePolicy", "", r.Path.Id, r.Body.ExpectedRevision, false, func(t *transaction) (api.QueueSnapshot, error) {
		old := t.queue.Policy.Shuffle
		if err := applyPolicy(&t.queue.Policy, r.Body); err != nil {
			return api.QueueSnapshot{}, err
		}
		if old != t.queue.Policy.Shuffle {
			t.order()
		}
		t.queueUpdated()
		return t.queueSnapshot(), nil
	})
}
func (c *Core) EditQueue(ctx context.Context, caller application.Caller, r api.EditQueueRequest) (api.QueueSnapshot, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.QueueSnapshot{}, err
	}
	if len(r.Body.Edits) > 200 {
		return api.QueueSnapshot{}, maximum(len(r.Body.Edits), 200)
	}
	return mutate(ctx, c, caller, "editQueue", "", r.Path.Id, r.Body.ExpectedRevision, false, func(t *transaction) (api.QueueSnapshot, error) {
		previousOrder := append([]string{}, t.queue.PlayOrder...)
		for _, edit := range r.Body.Edits {
			before := len(t.queue.Entries)
			if edit.BeforeEntryId != nil {
				before = t.index(*edit.BeforeEntryId)
				if before < 0 {
					return api.QueueSnapshot{}, apicore.InvalidRequest()
				}
			}
			switch edit.Kind {
			case "insert":
				if edit.TrackIds == nil {
					return api.QueueSnapshot{}, apicore.InvalidRequest()
				}
				if len(*edit.TrackIds) > 200 {
					return api.QueueSnapshot{}, maximum(len(*edit.TrackIds), 200)
				}
				if len(t.queue.Entries)+len(*edit.TrackIds) > 100000 {
					return api.QueueSnapshot{}, maximum(len(t.queue.Entries)+len(*edit.TrackIds), 100000)
				}
				if err := t.validateTracks(*edit.TrackIds); err != nil {
					return api.QueueSnapshot{}, err
				}
				t.queue.Entries = slices.Insert(t.queue.Entries, before, t.mint(*edit.TrackIds)...)
			case "remove", "move":
				if edit.EntryId == nil {
					return api.QueueSnapshot{}, apicore.InvalidRequest()
				}
				i := t.index(*edit.EntryId)
				if i < 0 {
					return api.QueueSnapshot{}, apicore.InvalidRequest()
				}
				if edit.Kind == "move" && edit.BeforeEntryId != nil && *edit.BeforeEntryId == *edit.EntryId {
					continue
				}
				entry := t.queue.Entries[i]
				t.queue.Entries = slices.Delete(t.queue.Entries, i, i+1)
				if edit.Kind == "move" {
					if i < before {
						before--
					}
					t.queue.Entries = slices.Insert(t.queue.Entries, before, entry)
				}
			default:
				return api.QueueSnapshot{}, apicore.InvalidRequest()
			}
		}
		old := t.runtime.CurrentEntryId
		removed := old != nil && t.index(*old) < 0
		if removed {
			t.queue.CurrentEntryId = nil
			t.runtime.CurrentEntryId = nil
			if len(t.queue.Entries) > 0 {
				// Continue with the entry that followed the removed one in
				// the play order, not the first entry in queue order.
				next := t.queue.Entries[0].EntryId
				if at := slices.Index(previousOrder, *old); at >= 0 {
					for _, candidate := range previousOrder[at+1:] {
						if t.index(candidate) >= 0 {
							next = candidate
							break
						}
					}
				}
				t.queue.CurrentEntryId = ptr(next)
				t.runtime.CurrentEntryId = t.queue.CurrentEntryId
			}
		}
		if t.queue.CurrentEntryId == nil && len(t.queue.Entries) > 0 {
			t.queue.CurrentEntryId = ptr(t.queue.Entries[0].EntryId)
			t.runtime.CurrentEntryId = t.queue.CurrentEntryId
		}
		t.order()
		t.runtime.PreparedEntryId = nil
		t.queueUpdated()
		if removed && t.session.Phase == "playing" {
			t.emitKind("stop")
			if err := t.startCurrent(); err != nil {
				return api.QueueSnapshot{}, err
			}
		}
		return t.queueSnapshot(), nil
	})
}
func (t *transaction) index(id string) int {
	for i, e := range t.queue.Entries {
		if e.EntryId == id {
			return i
		}
	}
	return -1
}
func (t *transaction) emit(action api.DirectiveAction, dependency *string) string {
	if t.session.EngineInstanceId == nil {
		return ""
	}
	t.session.DirectiveWatermark = increment(t.session.DirectiveWatermark)
	d := api.PlaybackDirective{Kind: "engine.directive", DirectiveId: t.c.id("directive"), SessionId: t.session.SessionId, AuthorityDeviceId: t.session.AuthorityDeviceId, TargetDeviceId: t.session.TargetDeviceId, EngineInstanceId: *t.session.EngineInstanceId, AuthorityEpoch: t.session.AuthorityEpoch, DirectiveSequence: t.session.DirectiveWatermark, Action: action, DependsOnSequence: dependency}
	t.pending = append(t.pending, d)
	t.published = append(t.published, d)
	t.topics["playback"] = true
	return d.DirectiveSequence
}
func (t *transaction) emitKind(kind string) string {
	var a api.DirectiveAction
	_ = json.Unmarshal([]byte(fmt.Sprintf(`{"kind":%q}`, kind)), &a)
	return t.emit(a, nil)
}
func (t *transaction) resolve(entry api.QueueEntry) (api.MediaResolution, error) {
	if t.c.options.Media == nil {
		return api.MediaResolution{}, missing()
	}
	a, err := t.currentAttachment()
	if err != nil {
		return api.MediaResolution{}, err
	}
	if a.State == "detached" {
		return api.MediaResolution{}, precondition(t.previousRevision, "target_detached")
	}
	return t.c.options.Media.Resolve(t.ctx, t.caller, entry.TrackId, t.session.TargetDeviceId, a.Profile)
}
func (t *transaction) prepare(entry api.QueueEntry, media api.MediaResolution, occ int, dependency *string) error {
	a := api.PrepareDirectiveAction{Kind: "prepare", EntryId: entry.EntryId, Media: media, EntryOccurrence: &occ}
	if t.queue.Policy.Analysed && t.runtime.Processing != nil && t.runtime.Processing.Normalisation && t.c.options.Loudness != nil {
		measured, ok, err := t.c.options.Loudness.IntegratedLoudness(t.ctx, entry.TrackId)
		if err != nil {
			return err
		}
		a.GainDb = NormalisationGainDb(t.runtime.Processing, measured, ok)
	}
	var action api.DirectiveAction
	_ = action.FromPrepareDirectiveAction(a)
	t.emit(action, dependency)
	return nil
}
func (t *transaction) startCurrent() error {
	if len(t.queue.Entries) == 0 {
		t.session.Phase = "stopped"
		return nil
	}
	if t.session.PendingClaim != nil {
		return nil
	}
	if t.queue.CurrentEntryId == nil {
		t.queue.CurrentEntryId = ptr(t.queue.PlayOrder[0])
		t.runtime.CurrentEntryId = t.queue.CurrentEntryId
	}
	i := slices.Index(t.queue.PlayOrder, *t.queue.CurrentEntryId)
	if i < 0 {
		return apicore.InvalidRequest()
	}
	return t.playFrom(i, false)
}
func (t *transaction) playFrom(start int, wrap bool) error {
	n := len(t.queue.PlayOrder)
	if n == 0 {
		t.session.Phase = "stopped"
		return nil
	}
	indices := make(map[string]int, n)
	for i, e := range t.queue.Entries {
		indices[e.EntryId] = i
	}
	for step := 0; step < n; step++ {
		i := start + step
		if i >= n {
			if !wrap {
				break
			}
			i %= n
		}
		entry := t.queue.Entries[indices[t.queue.PlayOrder[i]]]
		media, err := t.resolve(entry)
		if err != nil {
			return err
		}
		kind, err := media.Discriminator()
		if err != nil {
			return err
		}
		if kind == "unavailable" {
			continue
		}
		if kind != "ready" && kind != "preparing" {
			return apicore.InvalidRequest()
		}
		t.runtime.EntryOccurrence++
		t.runtime.CurrentEntryId = ptr(entry.EntryId)
		t.queue.CurrentEntryId = t.runtime.CurrentEntryId
		t.runtime.PositionSeconds = 0
		t.positionSampled = true
		t.runtime.PreparedEntryId = nil
		t.runtime.InterruptedReason = nil
		t.queueChanged = true
		if err = t.prepare(entry, media, t.runtime.EntryOccurrence, nil); err != nil {
			return err
		}
		prepareSequence := t.session.DirectiveWatermark
		// The host player keeps the volume it last received, and a new item
		// (or a new session) must not play before the session's volume is
		// applied, so the session volume is sent ahead of every play.
		var volume api.DirectiveAction
		_ = volume.FromSetVolumeDirectiveAction(api.SetVolumeDirectiveAction{Kind: "setVolume", Volume: t.runtime.Volume})
		t.emit(volume, nil)
		var play api.DirectiveAction
		_ = play.FromPlayDirectiveAction(api.PlayDirectiveAction{Kind: "play"})
		seq := t.emit(play, &prepareSequence)
		t.session.Phase = "playing"
		if kind == "preparing" {
			t.session.Phase = "preparing"
		}
		next := i + 1
		if next >= n && t.queue.Policy.Repeat == "all" {
			next = 0
		}
		if t.queue.Policy.Repeat == "one" {
			next = i
		}
		if next < n {
			prefetch := t.queue.Entries[indices[t.queue.PlayOrder[next]]]
			m, err := t.resolve(prefetch)
			if err != nil {
				return err
			}
			k, err := m.Discriminator()
			if err != nil {
				return err
			}
			if k != "unavailable" {
				if err = t.prepare(prefetch, m, t.runtime.EntryOccurrence+1, &seq); err != nil {
					return err
				}
				t.runtime.PreparedEntryId = ptr(prefetch.EntryId)
			}
		}
		return nil
	}
	t.session.Phase = "stopped"
	t.noPlayable = true
	t.runtime.PreparedEntryId = nil
	t.emitKind("stop")
	return nil
}
func (t *transaction) advance(ended bool) error {
	if len(t.queue.PlayOrder) == 0 {
		t.session.Phase = "stopped"
		return nil
	}
	i := -1
	if t.queue.CurrentEntryId != nil {
		i = slices.Index(t.queue.PlayOrder, *t.queue.CurrentEntryId)
	}
	if !ended || t.queue.Policy.Repeat != "one" {
		i++
	}
	if i >= len(t.queue.PlayOrder) {
		if t.queue.Policy.Repeat == "all" {
			i = 0
		} else {
			t.session.Phase = "stopped"
			t.emitKind("stop")
			return nil
		}
	}
	return t.playFrom(max(i, 0), t.queue.Policy.Repeat == "all")
}
func (c *Core) CommandPlayback(ctx context.Context, caller application.Caller, r api.CommandPlaybackRequest) (api.CommandReceipt, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.CommandReceipt{}, err
	}
	var cmd struct {
		Kind             string  `json:"kind"`
		ExpectedRevision string  `json:"expectedRevision"`
		IdempotencyKey   string  `json:"idempotencyKey"`
		PositionSeconds  float64 `json:"positionSeconds"`
		Volume           float64 `json:"volume"`
		EntryId          string  `json:"entryId"`
	}
	if json.Unmarshal(bytes(r.Body), &cmd) != nil || cmd.IdempotencyKey == "" {
		return api.CommandReceipt{}, apicore.InvalidRequest()
	}
	return mutate(ctx, c, caller, "commandPlayback", cmd.IdempotencyKey, r.Path.Id, cmd.ExpectedRevision, false, func(t *transaction) (api.CommandReceipt, error) {
		var err error
		switch cmd.Kind {
		case "play":
			err = t.startCurrent()
		case "pause":
			t.session.Phase = "paused"
			t.emitKind("pause")
		case "stop":
			t.session.Phase = "stopped"
			t.runtime.PositionSeconds = 0
			t.positionSampled = true
			t.runtime.PreparedEntryId = nil
			t.emitKind("stop")
		case "toggle":
			if t.session.Phase == "playing" || t.session.Phase == "preparing" {
				t.session.Phase = "paused"
				t.emitKind("pause")
			} else {
				err = t.startCurrent()
			}
		case "next":
			err = t.advance(false)
		case "previous":
			if len(t.queue.PlayOrder) > 0 {
				i := 0
				if t.queue.CurrentEntryId != nil {
					i = slices.Index(t.queue.PlayOrder, *t.queue.CurrentEntryId)
				}
				if t.runtime.PositionSeconds <= 3 {
					i--
					if i < 0 {
						i = len(t.queue.PlayOrder) - 1
					}
				}
				err = t.playFrom(max(i, 0), false)
			}
		case "jump":
			if t.index(cmd.EntryId) < 0 {
				return api.CommandReceipt{}, apicore.NotFound()
			}
			t.queue.CurrentEntryId = ptr(cmd.EntryId)
			t.runtime.CurrentEntryId = t.queue.CurrentEntryId
			err = t.startCurrent()
		case "seek":
			if cmd.PositionSeconds < 0 {
				return api.CommandReceipt{}, apicore.InvalidRequest()
			}
			t.runtime.PositionSeconds = cmd.PositionSeconds
			t.positionSampled = true
			var a api.DirectiveAction
			_ = a.FromSeekDirectiveAction(api.SeekDirectiveAction{Kind: "seek", PositionSeconds: cmd.PositionSeconds})
			t.emit(a, nil)
		case "setVolume":
			if cmd.Volume < 0 || cmd.Volume > 1 {
				return api.CommandReceipt{}, apicore.InvalidRequest()
			}
			t.runtime.Volume = cmd.Volume
			var a api.DirectiveAction
			_ = a.FromSetVolumeDirectiveAction(api.SetVolumeDirectiveAction{Kind: "setVolume", Volume: cmd.Volume})
			t.emit(a, nil)
		default:
			return api.CommandReceipt{}, apicore.InvalidRequest()
		}
		if err != nil {
			return api.CommandReceipt{}, err
		}
		if t.noPlayable {
			t.decisionError = noPlayableError()
		}
		t.topics["playback"] = true
		return api.CommandReceipt{CommandId: t.c.id("command"), AcceptedRevision: t.session.Revision, Status: "applied", RequestId: caller.RequestID}, nil
	})
}
