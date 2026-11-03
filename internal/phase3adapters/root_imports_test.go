package phase3adapters

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/discservice"
	"ux-music-sidecar/internal/mtpservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/cdrip"
)

type importScanner struct{}

func (importScanner) Scan(_ context.Context, paths []string) ([]scanner.Song, error) {
	songs := []scanner.Song{}
	for _, path := range paths {
		songs = append(songs, scanner.Song{Path: path, Title: "Imported", Album: "Album", Artist: "Artist", FileType: ".flac"})
	}
	return songs, nil
}

type importMTP struct{ mtpservice.MtpBackend }

func (importMTP) Devices(context.Context) ([]api.MtpDevice, error) {
	return []api.MtpDevice{{DeviceId: "dev_mtp", DisplayName: "Player", Connected: true}}, nil
}
func (importMTP) Open(context.Context, string) error { return nil }
func (importMTP) Storages(context.Context, string) ([]api.MtpStorage, error) {
	return []api.MtpStorage{{StorageId: "storage", DisplayName: "Memory", Capacity: "10000", FreeBytes: "9000"}}, nil
}
func (importMTP) Entries(context.Context, string, string, string) ([]api.MtpEntry, error) {
	n := "5"
	return []api.MtpEntry{{EntryId: "entry", StorageId: "storage", Name: "mtp.flac", Kind: "file", ByteSize: &n}}, nil
}
func (importMTP) Download(_ context.Context, _, _, path string) error {
	return os.WriteFile(path, []byte("audio"), 0600)
}

type importDisc struct{ discservice.DiscBackend }

func (importDisc) List(context.Context) ([]discservice.Drive, error) {
	return []discservice.Drive{{ID: "drive", TOC: cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 150, Audio: true}}, LeadOutLBA: 150}}}, nil
}
func (importDisc) RipTrack(_ context.Context, _ string, _ cdrip.Track, _ api.DiscRipCreateMode, _ api.DiscEncoding, path string) error {
	return os.WriteFile(path, []byte("audio"), 0600)
}

func TestNewRootMTPAndCDImports(t *testing.T) {
	for _, source := range []string{"mtp", "cd"} {
		t.Run(source, func(t *testing.T) {
			root := t.TempDir()
			now := time.Now()
			c := fixtureRuntime(t, Runtime{}, func(o *Options) {
				o.Clock = func() time.Time { return now }
				o.FileDialog = directoryDialog(root)
				o.Scanner = importScanner{}
				o.MTPBackend = importMTP{}
				o.DiscDrive = importDisc{}
			})
			ctx := context.Background()
			caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "select"}
			selected, err := c.platform.SelectLocalFiles(ctx, caller, api.SelectLocalFilesRequest{Body: api.FileSelectionRequest{Kind: "folder", Purpose: "libraryRoot"}})
			if err != nil {
				t.Fatal(err)
			}
			snap, err := c.options.Repository.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			revision := snap.Revision()
			snap.Close()
			caller.RequestID = "roots"
			_, err = c.catalog.SetLibraryRoots(ctx, caller, api.SetLibraryRootsRequest{Body: api.LibraryRootsSet{ExpectedRevision: revision, GrantIds: []string{selected.Grants[0].GrantId}}})
			if err != nil {
				t.Fatal(err)
			}
			// Expire the selected directory. The new output grant is not itself a selected root.
			now = selected.Grants[0].ExpiresAt
			output, err := c.platform.IssueGrant(ctx, "directory", root)
			if err != nil {
				t.Fatal(err)
			}
			var job api.Job
			if source == "mtp" {
				caller.RequestID = "open"
				session, err := c.mtp.OpenMtpSession(ctx, caller, api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
				if err != nil {
					t.Fatal(err)
				}
				caller.RequestID = "plan"
				ids := []string{"entry"}
				plan, err := c.mtp.PlanMtpTransfer(ctx, caller, api.PlanMtpTransferRequest{Body: api.MtpTransferPlanCreate{SessionId: session.SessionId, Direction: "download", DuplicatePolicy: "rename", EntryIds: &ids}})
				if err != nil {
					t.Fatal(err)
				}
				if result := waitJob(t, c, plan.JobId); result.Status != "succeeded" {
					t.Fatalf("plan: %+v", result)
				}
				caller.RequestID = "transfer"
				job, err = c.mtp.TransferMtpFiles(ctx, caller, api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: plan.JobId, OutputGrantId: &output.GrantId}})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				discs, err := c.disc.ListDiscs(ctx, caller, api.ListDiscsRequest{})
				if err != nil || len(discs.Items) != 1 {
					t.Fatalf("disc: %+v %v", discs, err)
				}
				disc := discs.Items[0]
				caller.RequestID = "rip"
				job, err = c.disc.RipDisc(ctx, caller, api.RipDiscRequest{Body: api.DiscRipCreate{DiscId: disc.DiscId, Metadata: api.DiscMetadata{ReleaseId: "manual", Title: "Album", Tracks: disc.Tracks}, Tracks: disc.Tracks, Mode: "secure", Encoding: api.DiscEncoding{Format: "flac"}, OutputGrantId: output.GrantId}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if result := waitJob(t, c, job.JobId); result.Status != "succeeded" {
				details, _ := json.Marshal(result.Error)
				items, _ := c.options.Jobs.ListJobItems(ctx, caller.Principal, result.JobId, api.JobItemQuery{})
				encoded, _ := json.Marshal(items)
				t.Fatalf("import parent: %s; items: %s", details, encoded)
			}
			deadline := time.Now().Add(15 * time.Second)
			for {
				snap, err := c.options.Repository.Snapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				tracks, _ := snap.List(storage.Tracks, repository.ListOptions{})
				locators, _ := snap.List(storage.FileLocators, repository.ListOptions{})
				snapshotErr := snap.Err()
				snap.Close()
				if snapshotErr != nil {
					t.Fatal(snapshotErr)
				}
				if len(tracks) == 1 && len(locators) == 1 {
					var locator api.FileLocator
					if err = json.Unmarshal(locators[0].Value, &locator); err != nil {
						t.Fatal(err)
					}
					canonicalRoot, err := filepath.EvalSymlinks(root)
					if err != nil {
						t.Fatal(err)
					}
					canonicalPath, err := filepath.EvalSymlinks(locator.Path)
					if err != nil {
						t.Fatal(err)
					}
					relative, err := filepath.Rel(canonicalRoot, canonicalPath)
					if err != nil || relative == "." || !filepath.IsLocal(relative) {
						t.Fatal("import outside new root")
					}
					data, err := os.ReadFile(locator.Path)
					if err != nil || string(data) != "audio" {
						t.Fatal("import bytes differ")
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("missing child import: %d tracks, %d locators", len(tracks), len(locators))
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}
