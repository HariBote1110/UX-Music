package contracttest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/discservice"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/cdrip"
	"ux-music-sidecar/server"
)

type phase3ImportScanner struct{}

func (phase3ImportScanner) Scan(_ context.Context, paths []string) ([]scanner.Song, error) {
	songs := []scanner.Song{}
	for _, path := range paths {
		songs = append(songs, scanner.Song{Path: path, Title: "Imported", Album: "Album", Artist: "Artist", FileType: ".flac"})
	}
	return songs, nil
}

type phase3Instance struct{}

func (phase3Instance) Status(context.Context) (api.LocalInstanceStatus, error) {
	return api.LocalInstanceStatus{State: "running", Mode: "gui", RepositoryRevision: "1", BootEpoch: "boot_test", InstanceId: "instance_test"}, nil
}

type phase3MTP struct{ emptyMTP }

func (phase3MTP) Devices(context.Context) ([]api.MtpDevice, error) {
	return []api.MtpDevice{{DeviceId: "dev_mtp", DisplayName: "Player", Connected: true}}, nil
}
func (phase3MTP) Open(context.Context, string) error  { return nil }
func (phase3MTP) Close(context.Context, string) error { return nil }
func (phase3MTP) Eject(context.Context, string) error { return nil }
func (phase3MTP) Storages(context.Context, string) ([]api.MtpStorage, error) {
	return []api.MtpStorage{{StorageId: "s1", DisplayName: "Memory", Capacity: "10000", FreeBytes: "9000"}}, nil
}
func (phase3MTP) Entries(context.Context, string, string, string) ([]api.MtpEntry, error) {
	return []api.MtpEntry{}, nil
}
func (phase3MTP) Upload(ctx context.Context, _, _, _, source string) error {
	_, err := os.ReadFile(source)
	return err
}

type phase3Disc struct{}

func (phase3Disc) List(context.Context) ([]discservice.Drive, error) {
	return []discservice.Drive{{ID: "drive", TOC: cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 150, Audio: true}}, LeadOutLBA: 150}, CDText: &cdrip.ReleaseInfo{ID: "cdtext", Title: "Disc", Tracks: []cdrip.Track{{Number: 1, Title: "One", Sectors: 150}}}}}, nil
}
func (phase3Disc) Eject(context.Context, string) error { return nil }
func (phase3Disc) RipTrack(_ context.Context, _ string, _ cdrip.Track, _ api.DiscRipCreateMode, _ api.DiscEncoding, path string) error {
	return os.WriteFile(path, []byte("ripped audio"), 0600)
}
func TestPhase3Platform(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "openMtpSession") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			dir := t.TempDir()
			song := filepath.Join(dir, "song.flac")
			if err := os.WriteFile(song, []byte("music"), 0600); err != nil {
				t.Fatal(err)
			}
			f := newFixture(t, server.APIRuntimeOptions{Phase3: phase3adapters.Options{Instance: phase3Instance{}, MTPBackend: phase3MTP{}, DiscDrive: phase3Disc{}, FileDialog: phase3Dialog{paths: []string{dir}}, Scanner: phase3ImportScanner{}}})
			e := newEndpoint(t, f, tr)
			invoke[api.DependencyStatus](t, e, "getDependencies", map[string]any{})
			invoke[api.DiagnosticSnapshot](t, e, "getDiagnostics", map[string]any{})
			invoke[api.LocalInstanceStatus](t, e, "getLocalInstanceStatus", map[string]any{})
			invoke[api.MtpDevicePage](t, e, "listMtpDevices", map[string]any{})
			s := invoke[api.MtpSession](t, e, "openMtpSession", map[string]any{"body": api.MtpSessionCreate{DeviceId: "dev_mtp"}})
			invoke[api.MtpStoragePage](t, e, "listMtpStorages", pathInput(s.SessionId, nil))
			invoke[api.MtpEntryPage](t, e, "listMtpEntries", pathInput(s.SessionId, nil))
			grant := invoke[api.FileSelection](t, e, "selectLocalFiles", map[string]any{"body": api.FileSelectionRequest{Kind: "folder", Purpose: "import"}}).Grants[0].GrantId
			j := invoke[api.Job](t, e, "planMtpTransfer", map[string]any{"body": api.MtpTransferPlanCreate{SessionId: s.SessionId, Direction: "upload", DuplicatePolicy: "rename", GrantIds: ptr([]string{grant}), PreserveHierarchy: false, Target: &api.MtpTransferTarget{StorageId: "s1"}}})
			awaitJob(t, e, j)
			transfer := invoke[api.Job](t, e, "transferMtpFiles", map[string]any{"body": api.MtpTransferCreate{PlanningJobId: j.JobId}})
			awaitJob(t, e, transfer)
			waitFor(t, func() bool {
				r := e.call(t, "closeMtpSession", fmt.Sprintf("close_mtp_%d", phase2Requests.Add(1)), jsonBytes(t, pathInput(s.SessionId, api.MtpSessionIdRequest{Id: s.SessionId})))
				if r.code() == "resource_busy" {
					return false
				}
				requireCode(t, r, "")
				return true
			})
			s = invoke[api.MtpSession](t, e, "openMtpSession", map[string]any{"body": api.MtpSessionCreate{DeviceId: "dev_mtp"}})
			invoke[api.MutationReceipt](t, e, "ejectMtpDevice", pathInput(s.SessionId, api.MtpSessionIdRequest{Id: s.SessionId}))
			discs := invoke[api.DiscPage](t, e, "listDiscs", map[string]any{})
			if len(discs.Items) != 1 {
				t.Fatal("disc missing")
			}
			j = invoke[api.Job](t, e, "searchDiscMetadata", map[string]any{"body": api.DiscMetadataSearch{Provider: "all"}})
			awaitJob(t, e, j)
			metadata := invoke[api.DiscMetadata](t, e, "selectDiscMetadata", map[string]any{"body": api.DiscMetadataSelect{SearchJobId: j.JobId, ReleaseId: "cdtext"}})
			j = invoke[api.Job](t, e, "ripDisc", map[string]any{"body": api.DiscRipCreate{DiscId: discs.Items[0].DiscId, Metadata: metadata, Tracks: metadata.Tracks, Mode: "burst", Encoding: api.DiscEncoding{Format: "flac"}, OutputGrantId: grant}})
			awaitJob(t, e, j)
			waitFor(t, func() bool {
				r := e.call(t, "ejectDisc", fmt.Sprintf("eject_disc_%d", phase2Requests.Add(1)), jsonBytes(t, pathInput(discs.Items[0].DiscId, api.DiscIdRequest{Id: discs.Items[0].DiscId})))
				if r.code() == "resource_busy" {
					return false
				}
				requireCode(t, r, "")
				return true
			})
		})
	}
}
func TestPhase3DialogOutcomes(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "selectLocalFiles") {
			continue
		}
		for _, outcome := range []string{"cancelled", "timedOut"} {
			t.Run(string(tr)+"/"+outcome, func(t *testing.T) {
				d := phase3Dialog{}
				if outcome == "timedOut" {
					d.err = context.DeadlineExceeded
				}
				f := newFixture(t, server.APIRuntimeOptions{Phase3: phase3adapters.Options{FileDialog: d}})
				e := newEndpoint(t, f, tr)
				v := invoke[api.FileSelection](t, e, "selectLocalFiles", map[string]any{"body": api.FileSelectionRequest{Kind: "file", Purpose: "import"}})
				if string(v.Status) != outcome {
					t.Fatalf("outcome=%s", v.Status)
				}
			})
		}
	}
}
func TestPhase3LegacyPreferences(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "importLegacyDevicePreferences") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			id := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
			if tr == lan {
				seedReceiver(t, f, "dev_contract")
				id.DeviceId = "dev_contract"
			}
			invoke[api.MutationReceipt](t, e, "importLegacyDevicePreferences", map[string]any{"body": api.LegacyDevicePreferenceImport{TargetDeviceId: id.DeviceId, MigrationId: "migration_contract", DefaultShuffle: true, DefaultRepeat: "all"}})
			saved := stored[api.LegacyDevicePreferenceImport](t, f, storage.DevicePlaybackDefaults, id.DeviceId)
			if !saved.DefaultShuffle || saved.DefaultRepeat != "all" {
				t.Fatal("legacy defaults not stored")
			}
		})
	}
}
