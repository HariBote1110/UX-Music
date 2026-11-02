package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// Report sequences restart with an engine instance; observation receipts are
// permanent and keyed by origin device. Continue the latter's durable sequence.
// The claimed host engine is the sole online writer for this origin.
func (h *hostEngine) nextObservationSequence() (string, error) {
	snap, err := h.runtime.repo.Snapshot(h.ctx)
	if err != nil {
		return "", err
	}
	defer snap.Close()
	prefix := h.runtime.hostDeviceID + "/"
	after := prefix
	var maximum uint64
	for {
		records, next := snap.List(storage.ObservationReceipts, repository.ListOptions{After: after, Limit: 200})
		finished := false
		for _, record := range records {
			if !strings.HasPrefix(record.ID, prefix) {
				finished = true
				break
			}
			var receipt api.ObservationReceiptRecord
			if err = json.Unmarshal(record.Value, &receipt); err != nil {
				return "", err
			}
			sequence, err := strconv.ParseUint(receipt.DeviceSequence, 10, 64)
			if err != nil {
				return "", err
			}
			maximum = max(maximum, sequence)
		}
		if next == "" || finished {
			break
		}
		after = next
	}
	if err = snap.Err(); err != nil {
		return "", err
	}
	if maximum == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(maximum+1, 10), nil
}

func (h *hostEngine) report(session, epoch string, report api.EngineReport) bool {
	h.sequence++
	report.DeviceSequence = strconv.FormatUint(h.sequence, 10)
	report.EngineInstanceId = h.instance
	report.AuthorityEpoch = epoch
	if report.Observation != nil && report.Observation.DeviceSequence == "" {
		sequence, err := h.nextObservationSequence()
		if err != nil {
			h.fence(session)
			return false
		}
		report.Observation.DeviceSequence = sequence
	}
	var batch api.EngineReportBatch
	_ = batch.FromOnlineEngineReportBatch(api.OnlineEngineReportBatch{Kind: "online", Reports: []api.EngineReport{report}})
	for {
		result, err := h.invoke(h.ctx, "reportPlaybackEngine", api.ReportPlaybackEngineRequest{Path: api.ReportPlaybackEnginePath{Id: session}, Body: batch})
		if err == nil {
			ack, e := result.(api.EngineReportResult).AsReportAck()
			if e != nil {
				h.fence(session)
				return false
			}
			if ack.ReportReceipts != nil {
				for _, receipt := range *ack.ReportReceipts {
					if receipt.Status == "rejected" {
						h.fence(session)
						return false
					}
				}
			}
			return true
		}
		if h.ctx.Err() != nil {
			return false
		}
		if err.Code != "resource_busy" && err.Code != "revision_conflict" && err.Code != "dependency_unavailable" {
			h.fence(session)
			return false
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-timer.C:
		case <-h.ctx.Done():
			timer.Stop()
			return false
		}
	}
}
