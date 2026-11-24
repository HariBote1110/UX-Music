package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// finalCheckpoint is a permanent protocol receipt, not a new entity schema.
// It freezes the executor's final boundary even while earlier gaps are filled.
type finalCheckpoint struct {
	Last     uint64
	State    api.OfflineState
	Phase    api.PlaybackSessionPhase
	BatchKey string
}

func executionKey(p api.OfflinePlaybackPlan) string {
	return "offline/execution/" + p.PlanId + "/" + p.ExecutionEpoch
}
func finalKey(p api.OfflinePlaybackPlan) string {
	return "offline/final/" + p.PlanId + "/" + p.ExecutionEpoch
}
func batchKey(p api.OfflinePlaybackPlan, b api.OfflineReconcileBatch) string {
	sum := sha256.Sum256(encode(b))
	return "offline/batch/" + p.PlanId + "/" + p.ExecutionEpoch + "/" + hex.EncodeToString(sum[:])
}
func receipt[T any](snap repository.Snapshot, key string) (T, bool, error) {
	var v T
	r, ok := snap.Receipt(key)
	if !ok {
		return v, false, snap.Err()
	}
	e := json.Unmarshal(r.Response, &v)
	return v, true, e
}
func (s *Service) authorise(snap repository.Snapshot, c application.Caller, p api.OfflinePlaybackPlan, forward *api.ForwardedEngineReportBatch) (application.Caller, error) {
	if e := scope(c, "receiver.report"); e != nil {
		return c, e
	}
	origin := p.TargetDeviceId
	d, e := load[api.Device](snap, storage.Devices, origin)
	if e != nil {
		if _, ok := e.(*apicore.APIError); ok {
			return c, apicore.Unauthenticated()
		}
		return c, e
	}
	if d.RevokedAt != nil || !s.options.Clock().Before(d.CredentialExpiresAt) {
		return c, apicore.Unauthenticated()
	}
	if forward == nil {
		if c.Principal.Kind != apicore.Device || c.Principal.DeviceID != origin {
			return c, apicore.PermissionDenied()
		}
	} else {
		if c.Principal.Kind != apicore.Device || forward.RelayDeviceId != c.Principal.DeviceID || forward.OriginDeviceId != origin || !slices.Contains(d.ReportRelayDeviceIds, c.Principal.DeviceID) {
			return c, apicore.PermissionDenied()
		}
	}
	credentialScopes := map[string]bool{}
	hasCredential := false
	generation := ""
	if b, ok := snap.Get(storage.Credentials, origin); ok {
		var credential api.CredentialRecord
		if e = json.Unmarshal(b, &credential); e != nil {
			return c, e
		}
		hasCredential = true
		generation = credential.CredentialGeneration
		if credential.RevokedAt != nil || credential.NeedsPairing || !s.options.Clock().Before(credential.ExpiresAt) {
			return c, apicore.Unauthenticated()
		}
		for _, name := range credential.Scopes {
			credentialScopes[string(name)] = true
		}
		if forward == nil && c.Principal.CredentialGeneration != "" && c.Principal.CredentialGeneration != generation {
			return c, apicore.Unauthenticated()
		}
	}
	if e = snap.Err(); e != nil {
		return c, e
	}
	grants := apicore.ScopeSet{}
	for _, name := range d.Scopes {
		if hasCredential && !credentialScopes[string(name)] {
			continue
		}
		if forward != nil || c.Principal.Scopes.Has(string(name)) {
			grants[string(name)] = struct{}{}
		}
	}
	effective := c
	effective.Principal = apicore.DevicePrincipal(origin, grants)
	effective.Principal.CredentialGeneration = generation
	if e = scope(effective, "receiver.report"); e != nil {
		return effective, e
	}
	if e = scope(effective, "history.append"); e != nil {
		return effective, e
	}
	return effective, nil
}
func ranges(received []api.SequenceRange, start uint64, first, last uint64) ([]api.SequenceRange, string, []api.SequenceRange, error) {
	type interval struct{ first, last uint64 }
	all := []interval{{first, last}}
	for _, r := range received {
		a, e := number(r.First)
		if e != nil {
			return nil, "", nil, e
		}
		b, e := number(r.Last)
		if e != nil {
			return nil, "", nil, e
		}
		all = append(all, interval{a, b})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].first < all[j].first })
	merged := []interval{}
	for _, r := range all {
		if len(merged) == 0 {
			merged = append(merged, r)
			continue
		}
		previous := &merged[len(merged)-1]
		if previous.last == math.MaxUint64 || r.first <= previous.last+1 {
			previous.last = max(previous.last, r.last)
		} else {
			merged = append(merged, r)
		}
	}
	out := []api.SequenceRange{}
	missing := []api.SequenceRange{}
	expected := start
	through := start - 1
	gap := false
	for _, r := range merged {
		out = append(out, api.SequenceRange{First: fmt.Sprint(r.first), Last: fmt.Sprint(r.last)})
		if r.first > expected {
			gap = true
			missing = append(missing, api.SequenceRange{First: fmt.Sprint(expected), Last: fmt.Sprint(r.first - 1)})
		}
		if !gap {
			through = r.last
		}
		expected = r.last + 1
	}
	return out, fmt.Sprint(through), missing, nil
}
func (s *Service) validateBatch(snap repository.Snapshot, p api.OfflinePlaybackPlan, record api.OfflinePlanRecord, b *api.OfflineReconcileBatch) (uint64, uint64, uint64, error) {
	first, e := number(b.FirstSequence)
	if e != nil {
		return 0, 0, 0, e
	}
	last, e := number(b.LastSequence)
	if e != nil {
		return 0, 0, 0, e
	}
	start := uint64(1)
	if record.StartingDeviceSequence != nil {
		start, e = number(*record.StartingDeviceSequence)
		if e != nil {
			return 0, 0, 0, e
		}
	}
	if start == 0 || first < start || last < first || last == math.MaxUint64 || last-first >= 200 || b.ReconcileId == "" || b.ExecutionEpoch != p.ExecutionEpoch {
		return 0, 0, 0, apicore.InvalidRequest()
	}
	if len(b.Reports) > 200 || len(b.Observations) > 200 {
		return 0, 0, 0, maximum(uint64(max(len(b.Reports), len(b.Observations))), 200)
	}
	entries, e := readPages[api.OfflineManifestEntry](snap, storage.OfflineManifestPages, p.PlanId, record.ManifestPages)
	if e != nil {
		return 0, 0, 0, e
	}
	byEntry := map[string]string{}
	for _, v := range entries {
		byEntry[v.EntryId] = v.TrackId
	}
	for _, report := range b.Reports {
		if report.Observation != nil {
			if !slices.ContainsFunc(b.Observations, func(o api.PlayObservation) bool { return o.ObservationId == report.Observation.ObservationId }) {
				b.Observations = append(b.Observations, *report.Observation)
			}
		}
	}
	if len(b.Observations) > 200 {
		return 0, 0, 0, maximum(uint64(len(b.Observations)), 200)
	}
	for i := range b.Observations {
		o := &b.Observations[i]
		n, e := number(o.DeviceSequence)
		// The entry must exist in the manifest: byEntry alone would return ""
		// for an unknown entry, which an empty TrackId would satisfy.
		track, known := "", false
		if o.EntryId != nil {
			track, known = byEntry[*o.EntryId]
		}
		if e != nil || n < first || n > last || o.OriginDeviceId != p.TargetDeviceId || !known || track != o.TrackId || o.EntryOccurrence == nil || *o.EntryOccurrence < 0 || o.PlaybackSessionId != nil && *o.PlaybackSessionId != p.SessionId || o.PlanId != nil && *o.PlanId != p.PlanId || o.ExecutionEpoch != nil && *o.ExecutionEpoch != p.ExecutionEpoch {
			return 0, 0, 0, apicore.InvalidRequest()
		}
		o.PlaybackSessionId = pointer(p.SessionId)
		o.PlanId = pointer(p.PlanId)
		o.ExecutionEpoch = pointer(p.ExecutionEpoch)
	}
	for _, r := range b.Reports {
		n, e := number(r.DeviceSequence)
		if e != nil || n < first || n > last || r.AuthorityEpoch != p.AuthorityEpoch {
			return 0, 0, 0, apicore.InvalidRequest()
		}
		if !slices.Contains([]string{"started", "paused", "ended", "failed", "position", "directiveAck"}, string(r.Kind)) {
			return 0, 0, 0, apicore.InvalidRequest()
		}
		owned := false
		after := ""
		for {
			attachments, next := snap.List(storage.EngineAttachments, repository.ListOptions{After: after, Limit: 1000})
			for _, item := range attachments {
				var a api.EngineAttachmentRecord
				if e = json.Unmarshal(item.Value, &a); e != nil {
					return 0, 0, 0, e
				}
				if a.EngineInstanceId == r.EngineInstanceId && a.TargetDeviceId == p.TargetDeviceId {
					owned = true
				}
			}
			if next == "" {
				break
			}
			after = next
		}
		if !owned {
			return 0, 0, 0, apicore.PermissionDenied()
		}
	}
	if b.IsFinal {
		if b.FinalState == nil {
			return 0, 0, 0, apicore.InvalidRequest()
		}
		state := b.FinalState
		i, shuffle, repeat, e := parseStateID(state.StateId)
		if e != nil || i >= len(entries) || state.EntryId == "" || math.IsNaN(state.PositionSeconds) || math.IsInf(state.PositionSeconds, 0) || state.PositionSeconds < 0 || shuffle != state.Shuffle || repeat != string(state.Repeat) {
			return 0, 0, 0, apicore.InvalidRequest()
		}
		orders := planOrders(p, entries)
		mode := 0
		if shuffle {
			mode = 1
		}
		if orders[mode][i] != state.EntryId {
			return 0, 0, 0, apicore.InvalidRequest()
		}
	}
	return first, last, start, nil
}
func phaseFor(b api.OfflineReconcileBatch) api.PlaybackSessionPhase {
	if b.FinalState != nil && b.FinalState.Phase != nil {
		return api.PlaybackSessionPhase(*b.FinalState.Phase)
	}
	phase := api.PlaybackSessionPhase("stopped")
	latest := uint64(0)
	for _, r := range b.Reports {
		n, _ := number(r.DeviceSequence)
		if n < latest {
			continue
		}
		switch r.Kind {
		case "started":
			phase = "playing"
			latest = n
		case "paused":
			phase = "paused"
			latest = n
		case "ended", "failed":
			phase = "stopped"
			latest = n
		}
	}
	return phase
}
func (s *Service) ReconcileReport(ctx context.Context, c application.Caller, r api.ReportPlaybackEngineRequest) (api.EngineReportResult, error) {
	kind, e := r.Body.Discriminator()
	if e != nil {
		return api.EngineReportResult{}, apicore.InvalidRequest()
	}
	var b api.OfflineReconcileBatch
	var forward *api.ForwardedEngineReportBatch
	switch kind {
	case "offline":
		b, e = r.Body.AsOfflineReconcileBatch()
	case "forwarded":
		v, err := r.Body.AsForwardedEngineReportBatch()
		e = err
		forward = &v
		b = v.ReportBatch
	default:
		return api.EngineReportResult{}, apicore.InvalidRequest()
	}
	if e != nil {
		return api.EngineReportResult{}, apicore.InvalidRequest()
	}
	unlock := s.lock(b.PlanId)
	defer unlock()
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.EngineReportResult{}, e
	}
	p, record, e := s.planAt(snap, b.PlanId)
	if e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	if e = valid(record); e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	if r.Path.Id != p.SessionId {
		snap.Close()
		return api.EngineReportResult{}, apicore.PermissionDenied()
	}
	effective, e := s.authorise(snap, c, p, forward)
	if e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	first, last, start, e := s.validateBatch(snap, p, record, &b)
	if e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	key := batchKey(p, b)
	rec, exists, e := s.reconcileAt(snap, p, b.ReconcileId)
	if e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	if exists && rec.Phase == "completed" {
		old, ok, err := receipt[api.ReconcileResult](snap, key)
		snap.Close()
		if err != nil {
			return api.EngineReportResult{}, err
		}
		if !ok {
			return api.EngineReportResult{}, precondition("execution_finalised")
		}
		if old.Phase != "completed" && b.IsFinal {
			return result(*rec.Result), nil
		}
		return result(old), nil
	}
	checkpoint, hasFinal, e := receipt[finalCheckpoint](snap, finalKey(p))
	if e != nil {
		snap.Close()
		return api.EngineReportResult{}, e
	}
	old, duplicate, e := receipt[api.ReconcileResult](snap, key)
	if e == nil && !duplicate {
		e = s.reportable(snap, p, record)
	}
	snap.Close()
	if e != nil {
		return api.EngineReportResult{}, e
	}
	if duplicate {
		if exists && rec.Phase == "finalising" {
			return s.complete(ctx, effective, p, rec, checkpoint, key)
		}
		return result(old), nil
	}
	if hasFinal && (last > checkpoint.Last || b.IsFinal) {
		return api.EngineReportResult{}, precondition("execution_finalised")
	}
	if b.IsFinal {
		for _, interval := range rec.ReceivedRanges {
			n, _ := number(interval.Last)
			if n > last {
				return api.EngineReportResult{}, precondition("final_boundary_mismatch")
			}
		}
		checkpoint = finalCheckpoint{Last: last, State: *b.FinalState, Phase: phaseFor(b), BatchKey: key}
		hasFinal = true
	}
	// The permanent batch receipt and range record are committed together with
	// history and statistics in the playback core's shared observation path.
	observations := slices.Clone(b.Observations)
	effective.RequestID = "offline/" + key
	var accepted api.ReconcileResult
	_, e = s.options.Playback.AcceptObservations(ctx, effective, p.TargetDeviceId, observations, p.ExecutionEpoch, p.PlanId, func(snap repository.Snapshot, _ api.PlaybackSession, ack api.ObservationAck) (repository.CommitRequest, error) {
		var q repository.CommitRequest
		_, current, e := s.planAt(snap, p.PlanId)
		if e != nil {
			return q, e
		}
		if e = valid(current); e != nil {
			return q, e
		}
		if e = s.reportable(snap, p, current); e != nil {
			return q, e
		}
		if _, e = s.authorise(snap, c, p, forward); e != nil {
			return q, e
		}
		currentRec, ok, e := s.reconcileAt(snap, p, b.ReconcileId)
		if e != nil {
			return q, e
		}
		if !ok {
			currentRec = api.ReconcileRecord{ReconcileId: b.ReconcileId, PlanId: p.PlanId, ExecutionEpoch: p.ExecutionEpoch, OriginDeviceId: p.TargetDeviceId, Phase: "collecting", ReceivedRanges: []api.SequenceRange{}}
		}
		merged, through, missing, e := ranges(currentRec.ReceivedRanges, start, first, last)
		if e != nil {
			return q, e
		}
		if hasFinal {
			n, _ := number(through)
			if n < checkpoint.Last && len(missing) == 0 {
				missing = append(missing, api.SequenceRange{First: fmt.Sprint(n + 1), Last: fmt.Sprint(checkpoint.Last)})
			}
		}
		currentRec.ReceivedRanges = merged
		currentRec.DurableThroughSequence = through
		session, e := load[api.PlaybackSession](snap, storage.PlaybackSessions, p.SessionId)
		if e != nil {
			return q, e
		}
		accepted = api.ReconcileResult{Kind: "reconcile", ReconcileId: b.ReconcileId, Phase: "collecting", ReportReceipts: []api.ReportReceipt{}, ObservationReceipts: ack.Receipts, DurableThroughSequence: through, MissingRanges: missing, PositionDisposition: "pending", AuthorityEpoch: session.AuthorityEpoch, SessionRevision: session.Revision, DirectiveWatermark: session.DirectiveWatermark, SnapshotRef: api.PageRef{Resource: "/playback-sessions/" + p.SessionId, SnapshotRevision: session.Revision, Cursor: p.SessionId}}
		for _, report := range b.Reports {
			reportKey := "offline/report/" + p.TargetDeviceId + "/" + report.DeviceSequence
			digest := sha256.Sum256(encode(report))
			hash := hex.EncodeToString(digest[:])
			old, exists, e := receipt[string](snap, reportKey)
			if e != nil {
				return q, e
			}
			if exists && old != hash {
				return q, precondition("report_sequence_conflict")
			}
			status := api.ReportReceiptStatus("applied")
			if exists {
				status = "duplicate"
			}
			accepted.ReportReceipts = append(accepted.ReportReceipts, api.ReportReceipt{Sequence: report.DeviceSequence, Status: status})
			q.Receipts = append(q.Receipts, repository.Receipt{Key: reportKey, Response: encode(hash)})
		}
		if hasFinal {
			currentRec.FinalState = &checkpoint.State
			n, _ := number(through)
			if n == checkpoint.Last && len(missing) == 0 {
				currentRec.Phase = "finalising"
				accepted.Phase = "finalising"
			}
		}
		currentRec.Result = &accepted
		rec = currentRec
		q.Entities = []repository.EntityChange{change(storage.OfflineReconciles, b.ReconcileId, currentRec)}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: encode(accepted)}, repository.Receipt{Key: executionKey(p), Response: encode(b.ReconcileId)})
		if hasFinal {
			q.Receipts = append(q.Receipts, repository.Receipt{Key: finalKey(p), Response: encode(checkpoint)})
		}
		return q, nil
	})
	if e != nil {
		return api.EngineReportResult{}, e
	}
	if rec.Phase == "finalising" {
		return s.complete(ctx, effective, p, rec, checkpoint, key)
	}
	return result(accepted), nil
}
func (s *Service) reconcileAt(snap repository.Snapshot, p api.OfflinePlaybackPlan, id string) (api.ReconcileRecord, bool, error) {
	existing, ok, e := receipt[string](snap, executionKey(p))
	if e != nil {
		return api.ReconcileRecord{}, false, e
	}
	if ok && existing != id {
		return api.ReconcileRecord{}, false, precondition("reconcile_id_mismatch")
	}
	b, ok := snap.Get(storage.OfflineReconciles, id)
	if !ok {
		return api.ReconcileRecord{}, false, snap.Err()
	}
	var rec api.ReconcileRecord
	e = json.Unmarshal(b, &rec)
	if e != nil {
		return rec, false, e
	}
	if rec.PlanId != p.PlanId || rec.ExecutionEpoch != p.ExecutionEpoch || rec.OriginDeviceId != p.TargetDeviceId {
		return rec, false, precondition("reconcile_id_mismatch")
	}
	return rec, true, nil
}
func result(v api.ReconcileResult) api.EngineReportResult {
	var r api.EngineReportResult
	_ = r.FromReconcileResult(v)
	return r
}
func (s *Service) complete(ctx context.Context, c application.Caller, p api.OfflinePlaybackPlan, rec api.ReconcileRecord, checkpoint finalCheckpoint, key string) (api.EngineReportResult, error) {
	if rec.FinalState == nil || rec.Result == nil {
		return api.EngineReportResult{}, apicore.InternalError()
	}
	c.RequestID = "offline/complete/" + p.PlanId + "/" + p.ExecutionEpoch
	var completed api.ReconcileResult
	// Terminal offline phases map to the session's stopped phase. They must
	// never be inferred as playing from an earlier report.
	phase := checkpoint.Phase
	if phase == "ended" || phase == "failed" {
		phase = "stopped"
	}
	_, e := s.options.Playback.CompleteOfflineReconcile(ctx, c, p.SessionId, p.ExecutionEpoch, playback.OfflineFinalState{State: *rec.FinalState, Phase: phase, TargetDeviceID: p.TargetDeviceId, AuthorityEpoch: p.AuthorityEpoch}, true, func(snap repository.Snapshot, session api.PlaybackSession, _ api.ObservationAck) (repository.CommitRequest, error) {
		q := repository.CommitRequest{}
		if _, e := s.authorise(snap, c, p, nil); e != nil {
			return q, e
		}
		_, record, e := s.planAt(snap, p.PlanId)
		if e != nil {
			return q, e
		}
		if e = valid(record); e != nil {
			return q, e
		}
		current, e := load[api.ReconcileRecord](snap, storage.OfflineReconciles, rec.ReconcileId)
		if e != nil {
			return q, e
		}
		if current.Phase != "finalising" {
			return q, precondition("reconcile_not_finalising")
		}
		completed = *current.Result
		completed.Phase = "completed"
		completed.PositionDisposition = "rejectedStaleAuthority"
		if session.TargetDeviceId == p.TargetDeviceId && session.AuthorityEpoch == next(p.AuthorityEpoch) && session.State != "closed" && session.OfflineExecution != nil && session.OfflineExecution.ExecutionEpoch == p.ExecutionEpoch {
			completed.PositionDisposition = "accepted"
		}
		completed.AuthorityEpoch = session.AuthorityEpoch
		completed.SessionRevision = session.Revision
		completed.DirectiveWatermark = session.DirectiveWatermark
		completed.SnapshotRef.SnapshotRevision = session.Revision
		current.Phase = "completed"
		current.Result = &completed
		current.PositionDisposition = pointer(api.ReconcileRecordPositionDisposition(completed.PositionDisposition))
		record.State = "retired"
		record.RetiredAt = pointer(s.options.Clock())
		q.Entities = []repository.EntityChange{change(storage.OfflineReconciles, rec.ReconcileId, current), change(storage.OfflinePlanRecords, p.PlanId, record)}
		q.Receipts = []repository.Receipt{{Key: key, Response: encode(completed)}}
		finalReply := completed
		if original, ok, e := receipt[api.ReconcileResult](snap, checkpoint.BatchKey); e != nil {
			return q, e
		} else if ok {
			finalReply.ObservationReceipts = original.ObservationReceipts
			finalReply.ReportReceipts = original.ReportReceipts
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: checkpoint.BatchKey, Response: encode(finalReply)})
		return q, nil
	})
	if e != nil {
		return api.EngineReportResult{}, e
	}
	// An uncertain previous commit can be replayed through playback's receipt;
	// retrieve the permanent result rather than relying on a callback invocation.
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.EngineReportResult{}, e
	}
	defer snap.Close()
	stored, e := load[api.ReconcileRecord](snap, storage.OfflineReconciles, rec.ReconcileId)
	if e != nil {
		return api.EngineReportResult{}, e
	}
	return result(*stored.Result), nil
}

// Pending revisions can journal reports while an ancestor is still executing.
func (s *Service) reportable(snap repository.Snapshot, p api.OfflinePlaybackPlan, record api.OfflinePlanRecord) error {
	if record.State == "active" || record.State == "retiring" {
		return nil
	}
	if record.State != "ready" && record.State != "transferring" && record.State != "verified" {
		return precondition("plan_not_active")
	}
	ancestor := p.BasePlanId
	for ancestor != nil {
		base, old, err := s.planAt(snap, *ancestor)
		if err != nil {
			return err
		}
		if old.State == "expired" || old.State == "retired" {
			return precondition("plan_not_active")
		}
		if old.State == "active" || old.State == "retiring" {
			return nil
		}
		ancestor = base.BasePlanId
	}
	return precondition("plan_not_active")
}
