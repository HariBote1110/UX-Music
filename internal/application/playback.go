package application

import (
	"context"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

func (f *Facade) registerPlaybackRoutes() {
	deps := f.deps
	f.routes["createPlaybackSession"] = route{port: deps.Playback, handler: bind(f, "createPlaybackSession", func(ctx context.Context, caller Caller, input apitypes.CreatePlaybackSessionRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.CreatePlaybackSession(ctx, caller, input)
	})}
	f.routes["listPlaybackSessions"] = route{port: deps.Playback, handler: bind(f, "listPlaybackSessions", func(ctx context.Context, caller Caller, input apitypes.ListPlaybackSessionsRequest) (apitypes.PlaybackSessionPage, error) {
		return deps.Playback.ListPlaybackSessions(ctx, caller, input)
	})}
	f.routes["getPlaybackSession"] = route{port: deps.Playback, handler: bind(f, "getPlaybackSession", func(ctx context.Context, caller Caller, input apitypes.GetPlaybackSessionRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.GetPlaybackSession(ctx, caller, input)
	})}
	f.routes["closePlaybackSession"] = route{port: deps.Playback, handler: bind(f, "closePlaybackSession", func(ctx context.Context, caller Caller, input apitypes.ClosePlaybackSessionRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.ClosePlaybackSession(ctx, caller, input)
	})}
	f.routes["commandPlayback"] = route{port: deps.Playback, handler: bind(f, "commandPlayback", func(ctx context.Context, caller Caller, input apitypes.CommandPlaybackRequest) (apitypes.CommandReceipt, error) {
		return deps.Playback.CommandPlayback(ctx, caller, input)
	})}
	f.routes["replaceQueue"] = route{port: deps.Playback, handler: bind(f, "replaceQueue", func(ctx context.Context, caller Caller, input apitypes.ReplaceQueueRequest) (apitypes.QueueSnapshot, error) {
		return deps.Playback.ReplaceQueue(ctx, caller, input)
	})}
	f.routes["editQueue"] = route{port: deps.Playback, handler: bind(f, "editQueue", func(ctx context.Context, caller Caller, input apitypes.EditQueueRequest) (apitypes.QueueSnapshot, error) {
		return deps.Playback.EditQueue(ctx, caller, input)
	})}
	f.routes["getQueue"] = route{port: deps.Playback, handler: bind(f, "getQueue", func(ctx context.Context, caller Caller, input apitypes.GetQueueRequest) (apitypes.QueueEntryPage, error) {
		return deps.Playback.GetQueue(ctx, caller, input)
	})}
	f.routes["setQueuePolicy"] = route{port: deps.Playback, handler: bind(f, "setQueuePolicy", func(ctx context.Context, caller Caller, input apitypes.SetQueuePolicyRequest) (apitypes.QueueSnapshot, error) {
		return deps.Playback.SetQueuePolicy(ctx, caller, input)
	})}
	f.routes["setPlaybackProcessing"] = route{port: deps.Playback, handler: bind(f, "setPlaybackProcessing", func(ctx context.Context, caller Caller, input apitypes.SetPlaybackProcessingRequest) (apitypes.PlaybackProcessing, error) {
		return deps.Playback.SetPlaybackProcessing(ctx, caller, input)
	})}
	f.routes["setPlaybackOutput"] = route{port: deps.Playback, handler: bind(f, "setPlaybackOutput", func(ctx context.Context, caller Caller, input apitypes.SetPlaybackOutputRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.SetPlaybackOutput(ctx, caller, input)
	})}
	f.routes["claimPlaybackTarget"] = route{port: deps.Playback, handler: bind(f, "claimPlaybackTarget", func(ctx context.Context, caller Caller, input apitypes.ClaimPlaybackTargetRequest) (apitypes.PlaybackSession, error) {
		return deps.Playback.ClaimPlaybackTarget(ctx, caller, input)
	})}
	f.routes["attachPlaybackEngine"] = route{port: deps.Playback, handler: bind(f, "attachPlaybackEngine", func(ctx context.Context, caller Caller, input apitypes.AttachPlaybackEngineRequest) (apitypes.EngineAttachment, error) {
		return deps.Playback.AttachPlaybackEngine(ctx, caller, input)
	})}
	f.routes["detachPlaybackEngine"] = route{port: deps.Playback, handler: bind(f, "detachPlaybackEngine", func(ctx context.Context, caller Caller, input apitypes.DetachPlaybackEngineRequest) (apitypes.MutationReceipt, error) {
		return deps.Playback.DetachPlaybackEngine(ctx, caller, input)
	})}
	f.routes["listPlaybackDirectives"] = route{port: deps.Playback, handler: bind(f, "listPlaybackDirectives", func(ctx context.Context, caller Caller, input apitypes.ListPlaybackDirectivesRequest) (apitypes.PlaybackDirectivePage, error) {
		return deps.Playback.ListPlaybackDirectives(ctx, caller, input)
	})}
	f.routes["appendPlayObservations"] = route{port: deps.Playback, handler: bind(f, "appendPlayObservations", func(ctx context.Context, caller Caller, input apitypes.AppendPlayObservationsRequest) (apitypes.ObservationAck, error) {
		return deps.Playback.AppendPlayObservations(ctx, caller, input)
	})}
	f.routes["listPlayHistory"] = route{port: deps.Playback, handler: bind(f, "listPlayHistory", func(ctx context.Context, caller Caller, input apitypes.ListPlayHistoryRequest) (apitypes.PlayHistoryPage, error) {
		return deps.Playback.ListPlayHistory(ctx, caller, input)
	})}
	f.routes["listOutputs"] = route{port: deps.Playback, handler: bind(f, "listOutputs", func(ctx context.Context, caller Caller, input apitypes.ListOutputsRequest) (apitypes.OutputPage, error) {
		return deps.Playback.ListOutputs(ctx, caller, input)
	})}
	f.routes["resolveMedia"] = route{port: deps.Media, handler: bind(f, "resolveMedia", func(ctx context.Context, caller Caller, input apitypes.ResolveMediaRequest) (apitypes.MediaResolution, error) {
		return deps.Media.ResolveMedia(ctx, caller, input)
	})}
	f.routes["inspectMedia"] = route{port: deps.Media, handler: bind(f, "inspectMedia", func(ctx context.Context, caller Caller, input apitypes.InspectMediaRequest) (apitypes.MediaHeaders, error) {
		return deps.Media.InspectMedia(ctx, caller, input)
	})}
	f.routes["reviseOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "reviseOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.ReviseOfflinePlaybackPlanRequest) (apitypes.OfflinePlaybackPlan, error) {
		return deps.Offline.ReviseOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["createOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "createOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.CreateOfflinePlaybackPlanRequest) (apitypes.Job, error) {
		return deps.Offline.CreateOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["getOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "getOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.GetOfflinePlaybackPlanRequest) (apitypes.OfflinePlaybackPlan, error) {
		return deps.Offline.GetOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["listOfflinePlanEntries"] = route{port: deps.Offline, handler: bind(f, "listOfflinePlanEntries", func(ctx context.Context, caller Caller, input apitypes.ListOfflinePlanEntriesRequest) (apitypes.OfflineManifestPage, error) {
		return deps.Offline.ListOfflinePlanEntries(ctx, caller, input)
	})}
	f.routes["listOfflinePlanTransitions"] = route{port: deps.Offline, handler: bind(f, "listOfflinePlanTransitions", func(ctx context.Context, caller Caller, input apitypes.ListOfflinePlanTransitionsRequest) (apitypes.OfflineTransitionPage, error) {
		return deps.Offline.ListOfflinePlanTransitions(ctx, caller, input)
	})}
	f.routes["ackOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "ackOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.AckOfflinePlaybackPlanRequest) (apitypes.OfflinePlanTransferState, error) {
		return deps.Offline.AckOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["activateOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "activateOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.ActivateOfflinePlaybackPlanRequest) (apitypes.CommandReceipt, error) {
		return deps.Offline.ActivateOfflinePlaybackPlan(ctx, caller, input)
	})}
	f.routes["retireOfflinePlaybackPlan"] = route{port: deps.Offline, handler: bind(f, "retireOfflinePlaybackPlan", func(ctx context.Context, caller Caller, input apitypes.RetireOfflinePlaybackPlanRequest) (apitypes.OfflinePlanState, error) {
		return deps.Offline.RetireOfflinePlaybackPlan(ctx, caller, input)
	})}
	var reportPort any
	if deps.Playback != nil || deps.Offline != nil {
		reportPort = reportServices{deps.Playback, deps.Offline}
	}
	f.routes["reportPlaybackEngine"] = route{port: reportPort, handler: bind(f, "reportPlaybackEngine", func(ctx context.Context, caller Caller, input apitypes.ReportPlaybackEngineRequest) (apitypes.EngineReportResult, error) {
		kind, err := input.Body.Discriminator()
		if err != nil {
			return apitypes.EngineReportResult{}, apicore.InvalidRequest()
		}
		switch kind {
		case "online":
			if available, reason := serviceAvailability(deps.Playback, "reportPlaybackEngine"); !available {
				return apitypes.EngineReportResult{}, unavailable(reason)
			}
			return deps.Playback.ReportPlaybackEngine(ctx, caller, input)
		case "offline", "forwarded":
			if available, reason := serviceAvailability(deps.Offline, "reportPlaybackEngine"); !available {
				return apitypes.EngineReportResult{}, unavailable(reason)
			}
			return deps.Offline.ReconcileReport(ctx, caller, input)
		default:
			return apitypes.EngineReportResult{}, apicore.InvalidRequest()
		}
	})}
}

// The operation has two independently optional implementations selected by batch kind.
type reportServices struct {
	playback PlaybackService
	offline  OfflineService
}

func (s reportServices) OperationAvailability(id string) (bool, string) {
	reason := "missingService"
	for _, port := range []any{s.playback, s.offline} {
		available, why := serviceAvailability(port, id)
		if available {
			return true, ""
		}
		if port != nil {
			reason = why
		}
	}
	return false, reason
}
