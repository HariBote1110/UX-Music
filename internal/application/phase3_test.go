package application

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	apitypes "ux-music-sidecar/api/generated/go"

	"ux-music-sidecar/api/generated/registry"
)

func TestEveryOperationRouted(t *testing.T) {
	f := New(Deps{})
	methods := map[string]bool{}
	tree, err := parser.ParseFile(token.NewFileSet(), "ports.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		if typ, ok := n.(*ast.InterfaceType); ok {
			for _, field := range typ.Methods.List {
				for _, name := range field.Names {
					methods[name.Name] = true
				}
			}
		}
		return true
	})
	for _, op := range registry.Operations {
		if op.ID == "getCapabilities" || op.ID == "subscribeEvents" || op.ID == "readMedia" {
			continue
		}
		t.Run(op.ID, func(t *testing.T) {
			method := strings.ToUpper(op.ID[:1]) + op.ID[1:]
			if !methods[method] {
				t.Errorf("missing port method %s", method)
			}
			r, ok := f.routes[op.ID]
			if !ok || r.handler == nil {
				t.Errorf("missing route %s", op.ID)
			}
			if available, reason := f.OperationAvailability(op.ID); available || reason != "missingService" {
				t.Errorf("nil port: %v %s", available, reason)
			}
		})
	}
}

func (p *fakePorts) AckSyncChanges(ctx context.Context, c Caller, in apitypes.AckSyncChangesRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "ackSyncChanges", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) BeginEmbedSession(ctx context.Context, c Caller, in apitypes.BeginEmbedSessionRequest) (out apitypes.EmbedSessionDescriptor, err error) {
	raw, err := p.result(ctx, "beginEmbedSession", "EmbedSessionDescriptor", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CancelPairingInvitation(ctx context.Context, c Caller, in apitypes.CancelPairingInvitationRequest) (out apitypes.PairingInvitation, err error) {
	raw, err := p.result(ctx, "cancelPairingInvitation", "PairingInvitation", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CloseMtpSession(ctx context.Context, c Caller, in apitypes.CloseMtpSessionRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "closeMtpSession", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CreateMtpDirectory(ctx context.Context, c Caller, in apitypes.CreateMtpDirectoryRequest) (out apitypes.MtpEntry, err error) {
	raw, err := p.result(ctx, "createMtpDirectory", "MtpEntry", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CreateSyncSnapshot(ctx context.Context, c Caller, in apitypes.CreateSyncSnapshotRequest) (out apitypes.SyncSnapshot, err error) {
	raw, err := p.result(ctx, "createSyncSnapshot", "SyncSnapshot", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) EjectDisc(ctx context.Context, c Caller, in apitypes.EjectDiscRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "ejectDisc", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) EjectMtpDevice(ctx context.Context, c Caller, in apitypes.EjectMtpDeviceRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "ejectMtpDevice", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) EndEmbedSession(ctx context.Context, c Caller, in apitypes.EndEmbedSessionRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "endEmbedSession", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetCache(ctx context.Context, c Caller, in apitypes.GetCacheRequest) (out apitypes.CacheState, err error) {
	raw, err := p.result(ctx, "getCache", "CacheState", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetCollectionPreferences(ctx context.Context, c Caller, in apitypes.GetCollectionPreferencesRequest) (out apitypes.CollectionPreferencePage, err error) {
	raw, err := p.result(ctx, "getCollectionPreferences", "CollectionPreferencePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetDependencies(ctx context.Context, c Caller, in apitypes.GetDependenciesRequest) (out apitypes.DependencyStatus, err error) {
	raw, err := p.result(ctx, "getDependencies", "DependencyStatus", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetDiagnostics(ctx context.Context, c Caller, in apitypes.GetDiagnosticsRequest) (out apitypes.DiagnosticSnapshot, err error) {
	raw, err := p.result(ctx, "getDiagnostics", "DiagnosticSnapshot", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetLocalInstanceStatus(ctx context.Context, c Caller, in apitypes.GetLocalInstanceStatusRequest) (out apitypes.LocalInstanceStatus, err error) {
	raw, err := p.result(ctx, "getLocalInstanceStatus", "LocalInstanceStatus", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetNetworkStatus(ctx context.Context, c Caller, in apitypes.GetNetworkStatusRequest) (out apitypes.NetworkStatus, err error) {
	raw, err := p.result(ctx, "getNetworkStatus", "NetworkStatus", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetPairingInvitation(ctx context.Context, c Caller, in apitypes.GetPairingInvitationRequest) (out apitypes.PairingInvitation, err error) {
	raw, err := p.result(ctx, "getPairingInvitation", "PairingInvitation", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetPairingSession(ctx context.Context, c Caller, in apitypes.GetPairingSessionRequest) (out apitypes.PairingSession, err error) {
	raw, err := p.result(ctx, "getPairingSession", "PairingSession", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetSidecarAssignment(ctx context.Context, c Caller, in apitypes.GetSidecarAssignmentRequest) (out apitypes.SidecarAssignment, err error) {
	raw, err := p.result(ctx, "getSidecarAssignment", "SidecarAssignment", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetSyncPolicy(ctx context.Context, c Caller, in apitypes.GetSyncPolicyRequest) (out apitypes.SyncPolicy, err error) {
	raw, err := p.result(ctx, "getSyncPolicy", "SyncPolicy", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) GetVisualisation(ctx context.Context, c Caller, in apitypes.GetVisualisationRequest) (out apitypes.VisualisationFrame, err error) {
	raw, err := p.result(ctx, "getVisualisation", "VisualisationFrame", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ImportLegacyDevicePreferences(ctx context.Context, c Caller, in apitypes.ImportLegacyDevicePreferencesRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "importLegacyDevicePreferences", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ImportSyncChanges(ctx context.Context, c Caller, in apitypes.ImportSyncChangesRequest) (out apitypes.SyncImportResult, err error) {
	raw, err := p.result(ctx, "importSyncChanges", "SyncImportResult", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListDevices(ctx context.Context, c Caller, in apitypes.ListDevicesRequest) (out apitypes.DevicePage, err error) {
	raw, err := p.result(ctx, "listDevices", "DevicePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListDiscs(ctx context.Context, c Caller, in apitypes.ListDiscsRequest) (out apitypes.DiscPage, err error) {
	raw, err := p.result(ctx, "listDiscs", "DiscPage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListMtpDevices(ctx context.Context, c Caller, in apitypes.ListMtpDevicesRequest) (out apitypes.MtpDevicePage, err error) {
	raw, err := p.result(ctx, "listMtpDevices", "MtpDevicePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListMtpEntries(ctx context.Context, c Caller, in apitypes.ListMtpEntriesRequest) (out apitypes.MtpEntryPage, err error) {
	raw, err := p.result(ctx, "listMtpEntries", "MtpEntryPage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListMtpStorages(ctx context.Context, c Caller, in apitypes.ListMtpStoragesRequest) (out apitypes.MtpStoragePage, err error) {
	raw, err := p.result(ctx, "listMtpStorages", "MtpStoragePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListPairingInvitations(ctx context.Context, c Caller, in apitypes.ListPairingInvitationsRequest) (out apitypes.PairingInvitationPage, err error) {
	raw, err := p.result(ctx, "listPairingInvitations", "PairingInvitationPage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListSyncChanges(ctx context.Context, c Caller, in apitypes.ListSyncChangesRequest) (out apitypes.SyncChangePage, err error) {
	raw, err := p.result(ctx, "listSyncChanges", "SyncChangePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) OpenMtpSession(ctx context.Context, c Caller, in apitypes.OpenMtpSessionRequest) (out apitypes.MtpSession, err error) {
	raw, err := p.result(ctx, "openMtpSession", "MtpSession", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) PlanPrefetch(ctx context.Context, c Caller, in apitypes.PlanPrefetchRequest) (out apitypes.TransferPlan, err error) {
	raw, err := p.result(ctx, "planPrefetch", "TransferPlan", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ReadSyncSnapshot(ctx context.Context, c Caller, in apitypes.ReadSyncSnapshotRequest) (out apitypes.SyncSnapshotPage, err error) {
	raw, err := p.result(ctx, "readSyncSnapshot", "SyncSnapshotPage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ReportEmbedEngine(ctx context.Context, c Caller, in apitypes.ReportEmbedEngineRequest) (out apitypes.ReportAck, err error) {
	raw, err := p.result(ctx, "reportEmbedEngine", "ReportAck", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) RevokeDevice(ctx context.Context, c Caller, in apitypes.RevokeDeviceRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "revokeDevice", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) RotateCredential(ctx context.Context, c Caller, in apitypes.RotateCredentialRequest) (out apitypes.DeviceCredential, err error) {
	raw, err := p.result(ctx, "rotateCredential", "DeviceCredential", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SelectDiscMetadata(ctx context.Context, c Caller, in apitypes.SelectDiscMetadataRequest) (out apitypes.DiscMetadata, err error) {
	raw, err := p.result(ctx, "selectDiscMetadata", "DiscMetadata", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SetCachePolicy(ctx context.Context, c Caller, in apitypes.SetCachePolicyRequest) (out apitypes.CacheState, err error) {
	raw, err := p.result(ctx, "setCachePolicy", "CacheState", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SetCollectionPreferences(ctx context.Context, c Caller, in apitypes.SetCollectionPreferencesRequest) (out apitypes.CollectionPreferencePage, err error) {
	raw, err := p.result(ctx, "setCollectionPreferences", "CollectionPreferencePage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SetSidecarAssignment(ctx context.Context, c Caller, in apitypes.SetSidecarAssignmentRequest) (out apitypes.SidecarAssignment, err error) {
	raw, err := p.result(ctx, "setSidecarAssignment", "SidecarAssignment", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SetSyncPeerAuthorisation(ctx context.Context, c Caller, in apitypes.SetSyncPeerAuthorisationRequest) (out apitypes.PeerAuthorisation, err error) {
	raw, err := p.result(ctx, "setSyncPeerAuthorisation", "PeerAuthorisation", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) SetSyncPolicy(ctx context.Context, c Caller, in apitypes.SetSyncPolicyRequest) (out apitypes.SyncPolicy, err error) {
	raw, err := p.result(ctx, "setSyncPolicy", "SyncPolicy", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) UpdateDevice(ctx context.Context, c Caller, in apitypes.UpdateDeviceRequest) (out apitypes.Device, err error) {
	raw, err := p.result(ctx, "updateDevice", "Device", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CancelUpload(ctx context.Context, c Caller, in apitypes.CancelUploadRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "cancelUpload", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CommitUpload(ctx context.Context, c Caller, in apitypes.CommitUploadRequest) (out apitypes.Asset, err error) {
	raw, err := p.result(ctx, "commitUpload", "Asset", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CreateRelay(ctx context.Context, c Caller, in apitypes.CreateRelayRequest) (out apitypes.Relay, err error) {
	raw, err := p.result(ctx, "createRelay", "Relay", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) CreateUpload(ctx context.Context, c Caller, in apitypes.CreateUploadRequest) (out apitypes.Upload, err error) {
	raw, err := p.result(ctx, "createUpload", "Upload", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ListRelays(ctx context.Context, c Caller, in apitypes.ListRelaysRequest) (out apitypes.RelayPage, err error) {
	raw, err := p.result(ctx, "listRelays", "RelayPage", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) ReadRelay(ctx context.Context, c Caller, in apitypes.ReadRelayRequest) (out apitypes.RelayStreamDescriptor, err error) {
	raw, err := p.result(ctx, "readRelay", "RelayStreamDescriptor", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) StopRelay(ctx context.Context, c Caller, in apitypes.StopRelayRequest) (out apitypes.MutationReceipt, err error) {
	raw, err := p.result(ctx, "stopRelay", "MutationReceipt", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}

func (p *fakePorts) WriteUpload(ctx context.Context, c Caller, in apitypes.WriteUploadRequest) (out apitypes.UploadOffset, err error) {
	raw, err := p.result(ctx, "writeUpload", "UploadOffset", in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	return
}
