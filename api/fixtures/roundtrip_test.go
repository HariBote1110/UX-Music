package fixtures_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	apitypes "ux-music-sidecar/api/generated/go"
)

type row struct {
	File, Schema, Expectation string
	UnknownFields             []string
}

func model(t *testing.T, name string) any {
	t.Helper()
	switch name {
	case "MediaProfile":
		return new(apitypes.MediaProfile)

	case "SetMediaProfile":
		return &apitypes.SetMediaProfile{}

	case "MediaProfilePatch":
		return &apitypes.MediaProfilePatch{}

	case "CachePolicy":
		return &apitypes.CachePolicy{}

	case "CachePolicyPatch":
		return &apitypes.CachePolicyPatch{}

	case "EngineProfile":
		return &apitypes.EngineProfile{}

	case "MediaResolve":
		return &apitypes.MediaResolve{}

	case "MediaPreparing":
		return &apitypes.MediaPreparing{}

	case "MediaUnavailable":
		return &apitypes.MediaUnavailable{}

	case "MediaReady":
		return &apitypes.MediaReady{}

	case "DownloadCreate":
		return &apitypes.DownloadCreate{}

	case "UploadRendition":
		return &apitypes.UploadRendition{}

	case "UploadCreate":
		return &apitypes.UploadCreate{}
	case "OfflinePlanEdit":
		return &apitypes.OfflinePlanEdit{}
	case "OfflinePlanInsert":
		return &apitypes.OfflinePlanInsert{}
	case "OfflinePlanMove":
		return &apitypes.OfflinePlanMove{}
	case "OfflinePlanRemove":
		return &apitypes.OfflinePlanRemove{}
	case "OfflinePlaybackPlan":
		return &apitypes.OfflinePlaybackPlan{}
	case "OfflinePlaybackPlanRevision":
		return &apitypes.OfflinePlaybackPlanRevision{}
	case "OfflineState":
		return &apitypes.OfflineState{}
	case "OfflineTransition":
		return &apitypes.OfflineTransition{}
	case "NormalisationCreate":
		return &apitypes.NormalisationCreate{}
	case "NormalisationPreviewResult":
		return &apitypes.NormalisationPreviewResult{}
	case "NormalisationPreviewItemResult":
		return &apitypes.NormalisationPreviewItemResult{}
	case "NormalisationItemResult":
		return &apitypes.NormalisationItemResult{}
	case "ReviseOfflinePlaybackPlanPath":
		return &apitypes.ReviseOfflinePlaybackPlanPath{}
	case "ReviseOfflinePlaybackPlanRequest":
		return &apitypes.ReviseOfflinePlaybackPlanRequest{}
	case "ReviseOfflinePlaybackPlanResponse":
		return &apitypes.ReviseOfflinePlaybackPlanResponse{}
	case "OfflineAction":
		return new(apitypes.OfflineAction)
	case "OperationId":
		return new(apitypes.OperationId)

	case "Equaliser":
		return &apitypes.Equaliser{}
	case "PlaybackPositionAnchor":
		return &apitypes.PlaybackPositionAnchor{}
	case "PlaybackSession":
		return &apitypes.PlaybackSession{}
	case "PlaybackTransitioned":
		return &apitypes.PlaybackTransitioned{}
	case "EmbedSessionDescriptor":
		return &apitypes.EmbedSessionDescriptor{}
	case "FeatureScopeListPatch":
		return &apitypes.FeatureScopeListPatch{}
	case "Album":
		return &apitypes.Album{}
	case "ArtworkAssignmentResult":
		return &apitypes.ArtworkAssignmentResult{}
	case "ArtworkAssociation":
		return &apitypes.ArtworkAssociation{}
	case "ArtworkAvailability":
		return &apitypes.ArtworkAvailability{}
	case "ArtworkDescriptor":
		return &apitypes.ArtworkDescriptor{}
	case "ArtworkRendition":
		return &apitypes.ArtworkRendition{}
	case "BooleanPatch":
		return &apitypes.BooleanPatch{}
	case "ByteSizePatch":
		return &apitypes.ByteSizePatch{}
	case "CachePolicyEvictionPolicyPatch":
		return &apitypes.CachePolicyEvictionPolicyPatch{}
	case "CredentialStore":
		return &apitypes.CredentialStore{}
	case "CreditListPatch":
		return &apitypes.CreditListPatch{}
	case "DirectiveAction":
		return &apitypes.DirectiveAction{}
	case "EngineReportBatch":
		return &apitypes.EngineReportBatch{}
	case "EngineReportResult":
		return &apitypes.EngineReportResult{}
	case "ErrorDetails":
		return &apitypes.ErrorDetails{}
	case "EventEnvelope":
		return &apitypes.EventEnvelope{}
	case "EventPayload":
		return &apitypes.EventPayload{}
	case "FailureResponse":
		return &apitypes.FailureResponse{}
	case "FileLocator":
		return &apitypes.FileLocator{}
	case "FileTrackSource":
		return &apitypes.FileTrackSource{}
	case "IdPatch":
		return &apitypes.IdPatch{}
	case "ImportSettings":
		return &apitypes.ImportSettings{}
	case "ImportSettingsCdRipModePatch":
		return &apitypes.ImportSettingsCdRipModePatch{}
	case "ImportSettingsDiscEncodingPatch":
		return &apitypes.ImportSettingsDiscEncodingPatch{}
	case "IntegerPatch":
		return &apitypes.IntegerPatch{}
	case "JobItemResult":
		return &apitypes.JobItemResult{}
	case "JobProgressPayload":
		return &apitypes.JobProgressPayload{}
	case "JobResult":
		return &apitypes.JobResult{}
	case "LegacyCountBase":
		return &apitypes.LegacyCountBase{}
	case "LegacyHistoryEntry":
		return &apitypes.LegacyHistoryEntry{}
	case "LegacyHistoryReference":
		return &apitypes.LegacyHistoryReference{}
	case "LegacyOriginCountBase":
		return &apitypes.LegacyOriginCountBase{}
	case "LegacyOriginHistoryEntry":
		return &apitypes.LegacyOriginHistoryEntry{}
	case "LibrarySettingsImportPolicyPatch":
		return &apitypes.LibrarySettingsImportPolicyPatch{}
	case "LibrarySettingsScanPolicyPatch":
		return &apitypes.LibrarySettingsScanPolicyPatch{}
	case "LocalIdentity":
		return &apitypes.LocalIdentity{}
	case "MediaResolution":
		return &apitypes.MediaResolution{}
	case "MediaResource":
		return &apitypes.MediaResource{}
	case "MigrationIssue":
		return &apitypes.MigrationIssue{}
	case "NumberPatch":
		return &apitypes.NumberPatch{}
	case "ObservationReceipt":
		return &apitypes.ObservationReceipt{}
	case "OriginalTechnicalMetadata":
		return &apitypes.OriginalTechnicalMetadata{}
	case "PartialDatePatch":
		return &apitypes.PartialDatePatch{}
	case "PlayObservation":
		return &apitypes.PlayObservation{}
	case "PlaybackCommand":
		return &apitypes.PlaybackCommand{}
	case "PlaybackSettings":
		return &apitypes.PlaybackSettings{}
	case "PlaybackSettingsDefaultRepeatPatch":
		return &apitypes.PlaybackSettingsDefaultRepeatPatch{}
	case "PlaybackSettingsEqualiserPatch":
		return &apitypes.PlaybackSettingsEqualiserPatch{}
	case "PlaybackSettingsSelectionPolicyPatch":
		return &apitypes.PlaybackSettingsSelectionPolicyPatch{}
	case "QueueSource":
		return &apitypes.QueueSource{}
	case "ReplicaProvenance":
		return &apitypes.ReplicaProvenance{}
	case "SelectionStatistic":
		return &apitypes.SelectionStatistic{}
	case "SettingsPatch":
		return &apitypes.SettingsPatch{}
	case "StringListPatch":
		return &apitypes.StringListPatch{}
	case "StringPatch":
		return &apitypes.StringPatch{}
	case "SyncEntityPayload":
		return &apitypes.SyncEntityPayload{}
	case "Track":
		return &apitypes.Track{}
	case "TrackAvailability":
		return &apitypes.TrackAvailability{}
	case "TrackIdListPatch":
		return &apitypes.TrackIdListPatch{}
	case "TrackMetadata":
		return &apitypes.TrackMetadata{}
	case "TrackMetadataPatch":
		return &apitypes.TrackMetadataPatch{}
	case "TrackSource":
		return &apitypes.TrackSource{}
	case "TrackStatistics":
		return &apitypes.TrackStatistics{}
	case "YouTubeTrackSource":
		return &apitypes.YouTubeTrackSource{}
	}
	t.Fatalf("fixture schema has no generated model: %s", name)
	return nil
}
func semantic(t *testing.T, b []byte) any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	var v any
	if e := d.Decode(&v); e != nil {
		t.Fatal(e)
	}
	return v
}
func TestGeneratedFixtureRoundTrip(t *testing.T) {
	var rows []row
	for _, name := range []string{"manifest.json", "manifest-p3-c2.json", "manifest-p3-c3.json"} {
		b, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		var part []row
		if e := json.Unmarshal(b, &part); e != nil {
			t.Fatal(e)
		}
		rows = append(rows, part...)
	}
	for _, r := range rows {
		t.Run(r.File, func(t *testing.T) {
			b, e := os.ReadFile(r.File)
			if e != nil {
				t.Fatal(e)
			}
			m := model(t, r.Schema)
			if e = json.Unmarshal(b, m); e != nil {
				t.Fatal(e)
			}
			if r.Expectation == "unknownKind" {
				var event apitypes.EventEnvelope
				if e = json.Unmarshal(b, &event); e != nil {
					t.Fatal(e)
				}
				kind, e := event.Payload.Discriminator()
				if e != nil {
					t.Fatal(e)
				}
				original := semantic(t, b).(map[string]any)["payload"].(map[string]any)["kind"]
				if kind != original {
					t.Fatal("unknown discriminator lost", kind)
				}
				if _, err := event.Payload.ValueByDiscriminator(); err == nil {
					t.Fatal("unknown kind was treated as a known variant")
				}
				out, err := json.Marshal(event)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(semantic(t, b), semantic(t, out)) {
					t.Fatal("unknown event data lost")
				}
				return
			}
			out, e := json.Marshal(m)
			if e != nil {
				t.Fatal(e)
			}
			want := semantic(t, b)
			for _, key := range r.UnknownFields {
				delete(want.(map[string]any), key)
			}
			if !reflect.DeepEqual(want, semantic(t, out)) {
				t.Fatalf("roundtrip mismatch\nwant: %s\ngot: %s", b, out)
			}
		})
	}
}
