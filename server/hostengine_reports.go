package server

import (
	"strconv"
	"time"

	api "ux-music-sidecar/api/generated/go"
)

// Report sequences restart with an engine instance; observation receipts are
// permanent and keyed by origin device. Continue the latter's durable sequence
// (APIRuntime.nextObservationSequence). The claimed host engine is the sole
// online writer for this origin.
func (h *hostEngine) report(session, epoch string, report api.EngineReport) bool {
	h.sequence++
	report.DeviceSequence = strconv.FormatUint(h.sequence, 10)
	report.EngineInstanceId = h.instance
	report.AuthorityEpoch = epoch
	if report.Observation != nil && report.Observation.DeviceSequence == "" {
		sequence, err := h.runtime.nextObservationSequence(h.ctx)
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
