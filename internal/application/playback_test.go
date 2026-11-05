package application

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

func (p *fakePorts) CreatePlaybackSession(ctx context.Context, caller Caller, input apitypes.CreatePlaybackSessionRequest) (apitypes.PlaybackSession, error) {
	var out apitypes.PlaybackSession
	raw, err := p.result(ctx, "createPlaybackSession", "PlaybackSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListPlaybackSessions(ctx context.Context, caller Caller, input apitypes.ListPlaybackSessionsRequest) (apitypes.PlaybackSessionPage, error) {
	var out apitypes.PlaybackSessionPage
	raw, err := p.result(ctx, "listPlaybackSessions", "PlaybackSessionPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ClosePlaybackSession(ctx context.Context, caller Caller, input apitypes.ClosePlaybackSessionRequest) (apitypes.PlaybackSession, error) {
	var out apitypes.PlaybackSession
	raw, err := p.result(ctx, "closePlaybackSession", "PlaybackSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) CommandPlayback(ctx context.Context, caller Caller, input apitypes.CommandPlaybackRequest) (apitypes.CommandReceipt, error) {
	var out apitypes.CommandReceipt
	raw, err := p.result(ctx, "commandPlayback", "CommandReceipt", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ReplaceQueue(ctx context.Context, caller Caller, input apitypes.ReplaceQueueRequest) (apitypes.QueueSnapshot, error) {
	var out apitypes.QueueSnapshot
	raw, err := p.result(ctx, "replaceQueue", "QueueSnapshot", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) EditQueue(ctx context.Context, caller Caller, input apitypes.EditQueueRequest) (apitypes.QueueSnapshot, error) {
	var out apitypes.QueueSnapshot
	raw, err := p.result(ctx, "editQueue", "QueueSnapshot", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) GetQueue(ctx context.Context, caller Caller, input apitypes.GetQueueRequest) (apitypes.QueueEntryPage, error) {
	var out apitypes.QueueEntryPage
	raw, err := p.result(ctx, "getQueue", "QueueEntryPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) SetQueuePolicy(ctx context.Context, caller Caller, input apitypes.SetQueuePolicyRequest) (apitypes.QueueSnapshot, error) {
	var out apitypes.QueueSnapshot
	raw, err := p.result(ctx, "setQueuePolicy", "QueueSnapshot", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) SetPlaybackProcessing(ctx context.Context, caller Caller, input apitypes.SetPlaybackProcessingRequest) (apitypes.PlaybackProcessing, error) {
	var out apitypes.PlaybackProcessing
	raw, err := p.result(ctx, "setPlaybackProcessing", "PlaybackProcessing", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) SetPlaybackOutput(ctx context.Context, caller Caller, input apitypes.SetPlaybackOutputRequest) (apitypes.PlaybackSession, error) {
	var out apitypes.PlaybackSession
	raw, err := p.result(ctx, "setPlaybackOutput", "PlaybackSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ClaimPlaybackTarget(ctx context.Context, caller Caller, input apitypes.ClaimPlaybackTargetRequest) (apitypes.PlaybackSession, error) {
	var out apitypes.PlaybackSession
	raw, err := p.result(ctx, "claimPlaybackTarget", "PlaybackSession", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) AttachPlaybackEngine(ctx context.Context, caller Caller, input apitypes.AttachPlaybackEngineRequest) (apitypes.EngineAttachment, error) {
	var out apitypes.EngineAttachment
	raw, err := p.result(ctx, "attachPlaybackEngine", "EngineAttachment", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) DetachPlaybackEngine(ctx context.Context, caller Caller, input apitypes.DetachPlaybackEngineRequest) (apitypes.MutationReceipt, error) {
	var out apitypes.MutationReceipt
	raw, err := p.result(ctx, "detachPlaybackEngine", "MutationReceipt", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ReportPlaybackEngine(ctx context.Context, caller Caller, input apitypes.ReportPlaybackEngineRequest) (apitypes.EngineReportResult, error) {
	var out apitypes.EngineReportResult
	raw, err := p.result(ctx, "reportPlaybackEngine", "EngineReportResult", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListPlaybackDirectives(ctx context.Context, caller Caller, input apitypes.ListPlaybackDirectivesRequest) (apitypes.PlaybackDirectivePage, error) {
	var out apitypes.PlaybackDirectivePage
	raw, err := p.result(ctx, "listPlaybackDirectives", "PlaybackDirectivePage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) AppendPlayObservations(ctx context.Context, caller Caller, input apitypes.AppendPlayObservationsRequest) (apitypes.ObservationAck, error) {
	var out apitypes.ObservationAck
	raw, err := p.result(ctx, "appendPlayObservations", "ObservationAck", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListPlayHistory(ctx context.Context, caller Caller, input apitypes.ListPlayHistoryRequest) (apitypes.PlayHistoryPage, error) {
	var out apitypes.PlayHistoryPage
	raw, err := p.result(ctx, "listPlayHistory", "PlayHistoryPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListOutputs(ctx context.Context, caller Caller, input apitypes.ListOutputsRequest) (apitypes.OutputPage, error) {
	var out apitypes.OutputPage
	raw, err := p.result(ctx, "listOutputs", "OutputPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ResolveMedia(ctx context.Context, caller Caller, input apitypes.ResolveMediaRequest) (apitypes.MediaResolution, error) {
	var out apitypes.MediaResolution
	raw, err := p.result(ctx, "resolveMedia", "MediaResolution", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) InspectMedia(ctx context.Context, caller Caller, input apitypes.InspectMediaRequest) (apitypes.MediaHeaders, error) {
	var out apitypes.MediaHeaders
	raw, err := p.result(ctx, "inspectMedia", "MediaHeaders", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) GetOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.GetOfflinePlaybackPlanRequest) (apitypes.OfflinePlaybackPlan, error) {
	var out apitypes.OfflinePlaybackPlan
	raw, err := p.result(ctx, "getOfflinePlaybackPlan", "OfflinePlaybackPlan", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListOfflinePlanEntries(ctx context.Context, caller Caller, input apitypes.ListOfflinePlanEntriesRequest) (apitypes.OfflineManifestPage, error) {
	var out apitypes.OfflineManifestPage
	raw, err := p.result(ctx, "listOfflinePlanEntries", "OfflineManifestPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ListOfflinePlanTransitions(ctx context.Context, caller Caller, input apitypes.ListOfflinePlanTransitionsRequest) (apitypes.OfflineTransitionPage, error) {
	var out apitypes.OfflineTransitionPage
	raw, err := p.result(ctx, "listOfflinePlanTransitions", "OfflineTransitionPage", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) AckOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.AckOfflinePlaybackPlanRequest) (apitypes.OfflinePlanTransferState, error) {
	var out apitypes.OfflinePlanTransferState
	raw, err := p.result(ctx, "ackOfflinePlaybackPlan", "OfflinePlanTransferState", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) ActivateOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.ActivateOfflinePlaybackPlanRequest) (apitypes.CommandReceipt, error) {
	var out apitypes.CommandReceipt
	raw, err := p.result(ctx, "activateOfflinePlaybackPlan", "CommandReceipt", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func (p *fakePorts) RetireOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.RetireOfflinePlaybackPlanRequest) (apitypes.OfflinePlanState, error) {
	var out apitypes.OfflinePlanState
	raw, err := p.result(ctx, "retireOfflinePlaybackPlan", "OfflinePlanState", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

var playbackOperations = []string{
	"createPlaybackSession",
	"listPlaybackSessions",
	"getPlaybackSession",
	"closePlaybackSession",
	"commandPlayback",
	"replaceQueue",
	"editQueue",
	"getQueue",
	"setQueuePolicy",
	"setPlaybackProcessing",
	"setPlaybackOutput",
	"claimPlaybackTarget",
	"attachPlaybackEngine",
	"detachPlaybackEngine",
	"reportPlaybackEngine",
	"listPlaybackDirectives",
	"appendPlayObservations",
	"listPlayHistory",
	"listOutputs",
}
var mediaOperations = []string{"resolveMedia", "inspectMedia"}
var offlineOperations = []string{"reviseOfflinePlaybackPlan", "createOfflinePlaybackPlan", "getOfflinePlaybackPlan", "listOfflinePlanEntries", "listOfflinePlanTransitions", "ackOfflinePlaybackPlan", "activateOfflinePlaybackPlan", "retireOfflinePlaybackPlan"}

func TestPlaybackFacade(t *testing.T) {
	t.Run("missing report service without repository", func(t *testing.T) {
		f := New(Deps{})
		if available, reason := f.OperationAvailability("reportPlaybackEngine"); available || reason != "missingService" {
			t.Fatalf("availability=%v, reason=%q", available, reason)
		}
	})
	t.Run("operations", func(t *testing.T) {
		f, d, p := setup(t)
		for _, id := range playbackOperations {
			t.Run(id, func(t *testing.T) {
				op, ok := registry.Lookup(id)
				if !ok {
					t.Fatal("unknown operation", id)
				}
				before := p.calls.Load()
				result, apiErr := invoke(d, id, fixture(op.RequestSchema), registry.Bridge)
				if apiErr != nil {
					t.Fatalf("%s: %v", id, apiErr)
				}
				if result.Status != op.SuccessStatus {
					t.Fatalf("status=%d, want %d", result.Status, op.SuccessStatus)
				}
				if p.calls.Load() != before+1 {
					t.Fatal("operation did not reach its service exactly once")
				}
				if available, reason := f.OperationAvailability(id); !available {
					t.Fatalf("unavailable: %s", reason)
				}
			})
		}
	})
	t.Run("missing services", func(t *testing.T) {
		_, _, p := setup(t)
		f := New(Deps{Repository: p.repo})
		d, err := apicore.NewDispatcher(apicore.Options{ValidateResponses: true, Capabilities: f})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.RegisterAll(d); err != nil {
			t.Fatal(err)
		}
		operations := append(append(append([]string{}, playbackOperations...), mediaOperations...), offlineOperations...)
		for _, id := range operations {
			t.Run(id, func(t *testing.T) {
				available, reason := f.OperationAvailability(id)
				if available || reason != "missingService" {
					t.Fatalf("availability=%v, reason=%q", available, reason)
				}
				_, apiErr := invoke(d, id, json.RawMessage(`{}`), registry.Bridge)
				if apiErr == nil || apiErr.Code != "capability_unavailable" {
					t.Fatalf("error=%v", apiErr)
				}
				if details, ok := apiErr.Details.(apitypes.CapabilityErrorDetails); !ok || details.Reason != "missingService" {
					t.Fatalf("details=%+v", apiErr.Details)
				}
			})
		}
	})
}

func (p *fakePorts) ReconcileReport(ctx context.Context, caller Caller, input apitypes.ReportPlaybackEngineRequest) (apitypes.EngineReportResult, error) {
	var out apitypes.EngineReportResult
	raw, err := p.result(ctx, "reconcileReport", "ReconcileResult", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return out, err
}

func phase2Dispatcher(t *testing.T, deps Deps) (*Facade, *apicore.Dispatcher) {
	t.Helper()
	f := New(deps)
	d, err := apicore.NewDispatcher(apicore.Options{ValidateResponses: true, Capabilities: f})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RegisterAll(d); err != nil {
		t.Fatal(err)
	}
	return f, d
}

func TestPlaybackFacadeMediaAndOffline(t *testing.T) {
	_, _, p := setup(t)
	_, d := phase2Dispatcher(t, Deps{Repository: p.repo, Media: p, Offline: p})
	for _, id := range append(append([]string{}, mediaOperations...), offlineOperations...) {
		t.Run(id, func(t *testing.T) {
			op, _ := registry.Lookup(id)
			before := p.calls.Load()
			result, apiErr := invoke(d, id, fixture(op.RequestSchema), registry.Bridge)
			if apiErr != nil {
				t.Fatal(apiErr)
			}
			if result.Status != op.SuccessStatus || p.calls.Load() != before+1 {
				t.Fatal("incorrect route", result)
			}
		})
	}
}

func TestPlaybackFacadeReportRouting(t *testing.T) {
	_, _, base := setup(t)
	for _, online := range []bool{false, true} {
		for _, offline := range []bool{false, true} {
			t.Run(fmt.Sprintf("online=%v/offline=%v", online, offline), func(t *testing.T) {
				p, o := &fakePorts{repo: base.repo}, &fakePorts{repo: base.repo}
				deps := Deps{Repository: base.repo}
				if online {
					deps.Playback = p
				}
				if offline {
					deps.Offline = o
				}
				f, d := phase2Dispatcher(t, deps)
				available, reason := f.OperationAvailability("reportPlaybackEngine")
				if available != (online || offline) {
					t.Fatalf("availability=%v, reason=%s", available, reason)
				}
				for _, batch := range []struct {
					kind, schema string
					available    bool
				}{
					{"online", "OnlineEngineReportBatch", online},
					{"offline", "OfflineReconcileBatch", offline},
					{"forwarded", "ForwardedEngineReportBatch", offline},
				} {
					t.Run(batch.kind, func(t *testing.T) {
						beforeP, beforeO := p.calls.Load(), o.calls.Load()
						raw, err := json.Marshal(map[string]any{"path": map[string]string{"id": "x"}, "body": json.RawMessage(fixture(batch.schema))})
						if err != nil {
							t.Fatal(err)
						}
						result, apiErr := invoke(d, "reportPlaybackEngine", raw, registry.Bridge)
						if !batch.available {
							if apiErr == nil || apiErr.Code != "capability_unavailable" {
								t.Fatalf("error=%v", apiErr)
							}
							details, ok := apiErr.Details.(apitypes.CapabilityErrorDetails)
							if !ok || details.Reason != "missingService" {
								t.Fatalf("details=%+v", apiErr.Details)
							}
							if p.calls.Load() != beforeP || o.calls.Load() != beforeO {
								t.Fatal("missing service called another port")
							}
							return
						}
						if apiErr != nil {
							t.Fatal(apiErr)
						}
						kind, err := result.Body.(apitypes.EngineReportResult).Discriminator()
						if err != nil {
							t.Fatal(err)
						}
						if batch.kind == "online" {
							if kind != "onlineAck" || p.calls.Load() != beforeP+1 || o.calls.Load() != beforeO {
								t.Fatal("online batch routed incorrectly")
							}
						} else if kind != "reconcile" || o.calls.Load() != beforeO+1 || p.calls.Load() != beforeP {
							t.Fatal("offline batch routed incorrectly")
						}
					})
				}
			})
		}
	}
}

func TestPlaybackFacadeCapabilities(t *testing.T) {
	_, _, p := setup(t)
	for _, enabled := range []string{"none", "playback", "media", "offline", "all"} {
		t.Run(enabled, func(t *testing.T) {
			deps := Deps{Repository: p.repo}
			if enabled == "playback" || enabled == "all" {
				deps.Playback = p
			}
			if enabled == "media" || enabled == "all" {
				deps.Media = p
			}
			if enabled == "offline" || enabled == "all" {
				deps.Offline = p
			}
			_, d := phase2Dispatcher(t, deps)
			result, apiErr := invoke(d, "getCapabilities", json.RawMessage(`{}`), registry.Bridge)
			if apiErr != nil {
				t.Fatal(apiErr)
			}
			byID := map[string]apitypes.OperationAvailability{}
			for _, item := range result.Body.(apitypes.Capabilities).Operations {
				byID[string(item.OperationId)] = item
			}
			for _, group := range []struct {
				ids       []string
				available bool
			}{
				{playbackOperations, deps.Playback != nil},
				{mediaOperations, deps.Media != nil},
				{offlineOperations, deps.Offline != nil},
			} {
				for _, id := range group.ids {
					want := group.available
					if id == "reportPlaybackEngine" {
						want = deps.Playback != nil || deps.Offline != nil
					}
					got, ok := byID[id]
					if !ok || got.Available != want {
						t.Errorf("%s: available=%v, present=%v, want %v", id, got.Available, ok, want)
					}
					if !want {
						if got.UnavailableReason == nil || got.UnavailableReason.Details == nil {
							t.Errorf("%s: missing unavailable reason", id)
							continue
						}
						details, err := got.UnavailableReason.Details.AsCapabilityErrorDetails()
						if err != nil || details.Reason != "missingService" {
							t.Errorf("%s: unavailable reason=%+v, error=%v", id, details, err)
						}
					}
				}
			}
			for _, id := range []string{"createRelay", "listRelays", "stopRelay"} {
				got, ok := byID[id]
				if !ok || got.Available {
					t.Errorf("relay operation: present=%v, available=%v, id=%s", ok, got.Available, id)
				}
			}
		})
	}
}

func TestPlaybackFacadeReportServiceAvailability(t *testing.T) {
	_, _, base := setup(t)
	for _, unavailableKind := range []string{"online", "offline", "forwarded"} {
		t.Run(unavailableKind, func(t *testing.T) {
			p, o := &fakePorts{repo: base.repo}, &fakePorts{repo: base.repo}
			schema := "OfflineReconcileBatch"
			if unavailableKind == "online" {
				p.reason = "missingEngine"
				schema = "OnlineEngineReportBatch"
			} else {
				o.reason = "missingEngine"
			}
			if unavailableKind == "forwarded" {
				schema = "ForwardedEngineReportBatch"
			}
			f, d := phase2Dispatcher(t, Deps{Repository: base.repo, Playback: p, Offline: o})
			if available, reason := f.OperationAvailability("reportPlaybackEngine"); !available {
				t.Fatal("other report service should remain available", reason)
			}
			input, err := json.Marshal(map[string]any{"path": map[string]string{"id": "x"}, "body": json.RawMessage(fixture(schema))})
			if err != nil {
				t.Fatal(err)
			}
			_, apiErr := invoke(d, "reportPlaybackEngine", input, registry.Bridge)
			if apiErr == nil || apiErr.Code != "capability_unavailable" {
				t.Fatalf("error=%v", apiErr)
			}
			if details, ok := apiErr.Details.(apitypes.CapabilityErrorDetails); !ok || details.Reason != "missingEngine" {
				t.Fatalf("details=%+v", apiErr.Details)
			}
			if p.calls.Load() != 0 || o.calls.Load() != 0 {
				t.Fatal("unavailable service was called")
			}
		})
	}
}

func TestPlaybackFacadeUnknownReport(t *testing.T) {
	_, _, p := setup(t)
	_, d := phase2Dispatcher(t, Deps{Repository: p.repo, Playback: p, Offline: p})
	_, apiErr := invoke(d, "reportPlaybackEngine", json.RawMessage(`{"path":{"id":"x"},"body":{"kind":"future","reports":[]}}`), registry.Bridge)
	if apiErr == nil || apiErr.Code != "invalid_request" {
		t.Fatalf("error=%v", apiErr)
	}
	if p.calls.Load() != 0 {
		t.Fatal("unknown report reached a service")
	}
}

func (p *fakePorts) ReviseOfflinePlaybackPlan(ctx context.Context, caller Caller, input apitypes.ReviseOfflinePlaybackPlanRequest) (out apitypes.OfflinePlaybackPlan, err error) {
	raw, err := p.result(ctx, "reviseOfflinePlaybackPlan", "OfflinePlaybackPlan", input)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}
