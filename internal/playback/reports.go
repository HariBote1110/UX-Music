package playback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func observationKey(o api.PlayObservation) string {
	if o.EntryOccurrence != nil && o.PlaybackSessionId != nil && o.EntryId != nil {
		epoch := "0"
		if o.ExecutionEpoch != nil {
			epoch = *o.ExecutionEpoch
		}
		identity := []any{*o.PlaybackSessionId, epoch, *o.EntryId, *o.EntryOccurrence}
		if o.PlanId != nil {
			identity = append(identity, *o.PlanId)
		}
		return string(bytes(identity))
	}
	return "observation/" + o.ObservationId
}
func originKey(origin, sequence string) string {
	return fmt.Sprintf("%s/%020d", origin, number(sequence))
}
func (t *transaction) acceptObservations(os []api.PlayObservation) (api.ObservationAck, error) {
	ack := api.ObservationAck{Receipts: []api.ObservationReceipt{}, DurableThrough: "0", MissingRanges: []api.SequenceRange{}}
	if len(os) == 0 {
		return ack, nil
	}
	if err := scope(t.caller, "history.append"); err != nil {
		return ack, err
	}
	if len(os) > 200 {
		return ack, maximum(len(os), 200)
	}
	existing, err := all[api.ObservationReceiptRecord](t.snap, storage.ObservationReceipts)
	if err != nil {
		return ack, err
	}
	sequences := map[string]api.ObservationReceiptRecord{}
	keys := map[string]bool{}
	ids := map[string]bool{}
	for _, r := range existing {
		sequences[originKey(r.OriginDeviceId, r.DeviceSequence)] = r
		keys[r.DedupKey] = true
		ids[r.ObservationId] = true
	}
	statistics := map[string]api.TrackStatistics{}
	origin := os[0].OriginDeviceId
	for _, o := range os {
		if o.OriginDeviceId != origin {
			return ack, apicore.InvalidRequest()
		}
		if t.caller.Principal.Kind != apicore.Local && t.caller.Principal.DeviceID != o.OriginDeviceId {
			return ack, apicore.PermissionDenied()
		}
		if _, ok := t.snap.Get(storage.Tracks, o.TrackId); !ok {
			return ack, apicore.InvalidRequest()
		}
		key := observationKey(o)
		receipt := api.ObservationReceipt{ObservationId: o.ObservationId, Status: "applied", AppliedAt: t.c.options.Clock()}
		sequenceKey := originKey(o.OriginDeviceId, o.DeviceSequence)
		if old, ok := sequences[sequenceKey]; ok {
			if old.ObservationId != o.ObservationId && old.DedupKey != key {
				return ack, apicore.InvalidRequest()
			}
			receipt.Status = "duplicate"
			receipt.AppliedAt = old.AcceptedAt
			ack.Receipts = append(ack.Receipts, receipt)
			continue
		}
		duplicate := keys[key] || ids[o.ObservationId]
		record := api.ObservationReceiptRecord{ObservationId: o.ObservationId, OriginDeviceId: o.OriginDeviceId, DeviceSequence: o.DeviceSequence, DedupKey: key, AcceptedAt: receipt.AppliedAt, HistoryAppended: !duplicate}
		t.put(storage.ObservationReceipts, sequenceKey, record)
		sequences[sequenceKey] = record
		if duplicate {
			receipt.Status = "duplicate"
		} else {
			keys[key] = true
			ids[o.ObservationId] = true
			t.put(storage.Observations, o.ObservationId, o)
			t.request.Appends = append(t.request.Appends, repository.AppendRecord{Stream: storage.HistoryStream, Value: bytes(api.PlayHistoryEntry{Observation: o, CountContribution: "counted"})})
			stats, ok := statistics[o.TrackId]
			if !ok {
				stats, _, err = read[api.TrackStatistics](t.snap, storage.TrackStatistics, o.TrackId)
				if err != nil {
					return ack, err
				}
				if stats.PlayCount == "" {
					stats.PlayCount = "0"
				}
			}
			stats.PlayCount = increment(stats.PlayCount)
			if stats.LastPlayedAt == nil || o.OccurredAt.After(*stats.LastPlayedAt) {
				stats.LastPlayedAt = ptr(o.OccurredAt)
			}
			statistics[o.TrackId] = stats
			t.topics["history"] = true
		}
		ack.Receipts = append(ack.Receipts, receipt)
	}
	for track, stats := range statistics {
		t.put(storage.TrackStatistics, track, stats)
	}
	numbers := []uint64{}
	for _, r := range sequences {
		if r.OriginDeviceId == origin {
			numbers = append(numbers, number(r.DeviceSequence))
		}
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	through := uint64(0)
	expected := uint64(1)
	gap := false
	for _, n := range numbers {
		if n < expected {
			continue
		}
		if n > expected {
			gap = true
			ack.MissingRanges = append(ack.MissingRanges, api.SequenceRange{First: fmt.Sprint(expected), Last: fmt.Sprint(n - 1)})
		}
		if !gap {
			through = n
		}
		expected = n + 1
	}
	ack.DurableThrough = fmt.Sprint(through)
	return ack, t.snap.Err()
}
func (c *Core) AppendPlayObservations(ctx context.Context, caller application.Caller, r api.AppendPlayObservationsRequest) (api.ObservationAck, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "history.append"); err != nil {
		return api.ObservationAck{}, err
	}
	return mutate(ctx, c, caller, "appendPlayObservations", "", "", "", true, func(t *transaction) (api.ObservationAck, error) { return t.acceptObservations(r.Body.Observations) })
}
// syntheticSequence returns a device sequence for a synthetic observation
// that cannot collide with a real observation receipt from the same origin.
// Report sequences and observation sequences are separate counters, so
// reusing the report's sequence (the previous behaviour) could clash with a
// stored receipt and fail the whole report batch as a conflict.
func (t *transaction) syntheticSequence(origin string) string {
	if t.observationSeq == nil {
		t.observationSeq = map[string]uint64{}
	}
	next, ok := t.observationSeq[origin]
	if !ok {
		receipts, err := all[api.ObservationReceiptRecord](t.snap, storage.ObservationReceipts)
		if err == nil {
			for _, r := range receipts {
				if r.OriginDeviceId == origin {
					next = max(next, number(r.DeviceSequence))
				}
			}
		}
	}
	next++
	t.observationSeq[origin] = next
	return fmt.Sprint(next)
}

// reserveObservationSequence raises the synthetic-sequence floor for an
// origin so sequences minted later in the same transaction stay above the
// real observations carried by the current batch.
func (t *transaction) reserveObservationSequence(origin, sequence string) {
	if t.observationSeq == nil {
		t.observationSeq = map[string]uint64{}
	}
	if n := number(sequence); n > t.observationSeq[origin] {
		t.observationSeq[origin] = n
	}
}

func (t *transaction) synthetic(report api.EngineReport) *api.PlayObservation {
	if t.runtime.CurrentEntryId == nil {
		return nil
	}
	i := t.index(*t.runtime.CurrentEntryId)
	if i < 0 {
		return nil
	}
	o := api.PlayObservation{OriginDeviceId: t.session.TargetDeviceId, DeviceSequence: t.syntheticSequence(t.session.TargetDeviceId), PlaybackSessionId: ptr(t.session.SessionId), ExecutionEpoch: ptr(t.session.AuthorityEpoch), EntryId: t.runtime.CurrentEntryId, EntryOccurrence: ptr(t.runtime.EntryOccurrence), TrackId: t.queue.Entries[i].TrackId, OccurredAt: t.c.options.Clock(), ElapsedMilliseconds: int(t.runtime.PositionSeconds * 1000), FinishReason: "ended"}
	sum := sha256.Sum256([]byte(observationKey(o)))
	o.ObservationId = "obs_" + hex.EncodeToString(sum[:])
	return &o
}
func (t *transaction) acknowledge(ack api.DirectiveAck) error {
	var directive *api.PlaybackDirective
	for i := range t.pending {
		if t.pending[i].DirectiveSequence == ack.DirectiveSequence && t.pending[i].DirectiveId == ack.DirectiveId {
			directive = &t.pending[i]
			break
		}
	}
	if directive == nil {
		if number(ack.DirectiveSequence) <= number(t.session.AckedDirectiveWatermark) || t.acked[ack.DirectiveSequence] {
			return nil
		}
		return precondition(t.previousRevision, "unknown_directive")
	}
	d := *directive
	t.acked[d.DirectiveSequence] = true
	t.dropped = append(t.dropped, d.DirectiveId)
	remaining := make([]api.PlaybackDirective, 0, len(t.pending)-1)
	for _, p := range t.pending {
		if p.DirectiveId != d.DirectiveId {
			remaining = append(remaining, p)
		}
	}
	t.pending = remaining
	for t.acked[increment(t.session.AckedDirectiveWatermark)] {
		next := increment(t.session.AckedDirectiveWatermark)
		delete(t.acked, next)
		t.session.AckedDirectiveWatermark = next
	}
	kind, _ := d.Action.Discriminator()
	if ack.Outcome == "failed" {
		if ack.Error != nil && (ack.Error.Code == "media_format_unavailable" || ack.Error.Code == "not_found") {
			return t.advance(false)
		}
		t.session.Phase = "stopped"
		t.emitKind("stop")
	} else if ack.Outcome == "applied" && kind == "stop" {
		if t.session.State == "closing" {
			t.session.State = "closed"
			t.session.Phase = "stopped"
			t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("closed"))
		}
		if t.session.PendingClaim != nil {
			return t.tryCompleteClaim(t)
		}
	}
	return nil
}
func (c *Core) ReportPlaybackEngine(ctx context.Context, caller application.Caller, r api.ReportPlaybackEngineRequest) (api.EngineReportResult, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "receiver.report"); err != nil {
		return api.EngineReportResult{}, err
	}
	kind, err := r.Body.Discriminator()
	if err != nil || kind != "online" {
		return api.EngineReportResult{}, apicore.InvalidRequest()
	}
	batch, err := r.Body.AsOnlineEngineReportBatch()
	if err != nil {
		return api.EngineReportResult{}, apicore.InvalidRequest()
	}
	if len(batch.Reports) > 200 {
		return api.EngineReportResult{}, maximum(len(batch.Reports), 200)
	}
	c.topology.RLock()
	defer c.topology.RUnlock()
	unlock, err := c.lockRelated(ctx, r.Path.Id)
	if err != nil {
		return api.EngineReportResult{}, err
	}
	defer unlock()
	return mutateLocked(ctx, c, caller, "reportPlaybackEngine", "", r.Path.Id, "", true, c.memory(r.Path.Id), func(t *transaction) (api.EngineReportResult, error) {
		ack := api.ReportAck{Kind: "onlineAck", AcceptedThrough: t.runtime.LastAcceptedReportSequence, DirectiveWatermark: t.session.DirectiveWatermark, ObservationReceipts: []api.ObservationReceipt{}}
		receipts := []api.ReportReceipt{}
		attachments, err := all[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments)
		if err != nil {
			return api.EngineReportResult{}, err
		}
		observations := []api.PlayObservation{}
		for _, report := range batch.Reports {
			if report.Observation != nil {
				t.reserveObservationSequence(report.Observation.OriginDeviceId, report.Observation.DeviceSequence)
			}
		}
		for _, report := range batch.Reports {
			var attachment *api.EngineAttachmentRecord
			for i := range attachments {
				if attachments[i].EngineInstanceId == report.EngineInstanceId {
					attachment = &attachments[i]
					break
				}
			}
			if attachment == nil || !c.owns(caller, attachment.TargetDeviceId) {
				return api.EngineReportResult{}, apicore.PermissionDenied()
			}
			if report.Observation != nil {
				if report.Observation.OriginDeviceId != attachment.TargetDeviceId {
					return api.EngineReportResult{}, apicore.PermissionDenied()
				}
				// Observations are collected even for reports that turn out
				// stale or duplicate: a play that really happened still
				// belongs in history (see TestSessionTargetLifecycleLateObservation).
				observations = append(observations, *report.Observation)
			}
			receipt := api.ReportReceipt{Sequence: report.DeviceSequence, Status: "applied"}
			stale := t.session.ExecutionMode == "offlineExecuting" && report.Kind != "directiveAck" || t.session.State == "closed" || attachment.State == "detached" || t.session.EngineInstanceId == nil || report.EngineInstanceId != *t.session.EngineInstanceId || report.AuthorityEpoch != t.session.AuthorityEpoch
			if stale {
				receipt.Status = "rejected"
				reason := "stale_authority"
				if attachment.State == "detached" {
					reason = "engine_detached"
				}
				e := precondition(t.previousRevision, reason).ErrorDTO()
				receipt.Error = &e
				receipts = append(receipts, receipt)
				continue
			}
			if number(report.DeviceSequence) <= number(t.runtime.LastAcceptedReportSequence) {
				receipt.Status = "duplicate"
				receipts = append(receipts, receipt)
				continue
			}
			if report.Kind == "directiveAck" {
				if report.DirectiveAck == nil {
					return api.EngineReportResult{}, apicore.InvalidRequest()
				}
				if err = t.acknowledge(*report.DirectiveAck); err != nil {
					receipt.Status = "rejected"
					if e, ok := err.(*apicore.APIError); ok {
						dto := e.ErrorDTO()
						receipt.Error = &dto
					} else {
						return api.EngineReportResult{}, err
					}
					receipts = append(receipts, receipt)
					continue
				}
			}
			if report.PositionSeconds != nil {
				t.runtime.PositionSeconds = *report.PositionSeconds
				t.positionSampled = true
				t.runtime.PositionObservedAt = ptr(c.options.Clock())
			}
			switch report.Kind {
			case "position", "directiveAck":
			case "started":
				if t.session.State == "open" {
					t.session.Phase = "playing"
				}
			case "paused":
				t.session.Phase = "paused"
			case "ended":
				if report.Observation == nil {
					if o := t.synthetic(report); o != nil {
						observations = append(observations, *o)
					}
				}
				if t.session.State == "open" && t.session.PendingClaim == nil {
					if err = t.advance(true); err != nil {
						return api.EngineReportResult{}, err
					}
				}
			case "failed":
				if report.Error != nil && report.Error.Code == "media_format_unavailable" {
					err = t.advance(false)
				} else {
					t.session.Phase = "stopped"
					t.emitKind("stop")
				}
				if err != nil {
					return api.EngineReportResult{}, err
				}
			default:
				return api.EngineReportResult{}, apicore.InvalidRequest()
			}
			if t.session.EngineInstanceId != nil && *t.session.EngineInstanceId == report.EngineInstanceId {
				t.runtime.LastAcceptedReportSequence = report.DeviceSequence
			}
			attachment.ReportSequence = report.DeviceSequence
			t.put(storage.EngineAttachments, attachment.AttachmentId, *attachment)
			t.topics["playback"] = true
			receipts = append(receipts, receipt)
		}
		if err = t.finishWaitingClaims(); err != nil {
			return api.EngineReportResult{}, err
		}
		if len(observations) > 0 {
			oa, err := t.acceptObservations(observations)
			if err != nil {
				return api.EngineReportResult{}, err
			}
			ack.ObservationReceipts = oa.Receipts
		}
		ack.AcceptedThrough = t.runtime.LastAcceptedReportSequence
		ack.DirectiveWatermark = t.session.DirectiveWatermark
		ack.ReportReceipts = &receipts
		var result api.EngineReportResult
		_ = result.FromReportAck(ack)
		return result, nil
	})
}
