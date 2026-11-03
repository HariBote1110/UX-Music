package phase3adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

func TestGrantIssuerMultiFile(t *testing.T) {
	c := fixture(t)
	paths := []string{filepath.Join(c.options.DataDir, "first.flac"), filepath.Join(c.options.DataDir, "second.flac")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	local := application.Caller{Principal: apicore.LocalPrincipal()}
	id, err := (grantIssuer{c.platform}).IssueFileGrant(context.Background(), local, paths)
	if err != nil {
		t.Fatal(err)
	}
	got, kind, err := (grantResolver{c.platform}).ResolveGrant(context.Background(), local, id)
	if err != nil || kind != "file" || !reflect.DeepEqual(got, paths) {
		t.Fatalf("grants: %v %s %v", got, kind, err)
	}
	other := caller()
	if _, _, err = (grantResolver{c.platform}).ResolveGrant(context.Background(), other, id); err == nil {
		t.Fatal("file grant leaked across principals")
	}
}

func TestImportLyricsPurpose(t *testing.T) {
	c := fixture(t)
	path := filepath.Join(c.options.DataDir, "song.txt")
	if err := os.WriteFile(path, []byte("lyrics"), 0600); err != nil {
		t.Fatal(err)
	}
	grant, err := c.platform.IssueGrant(context.Background(), "file", path)
	if err != nil {
		t.Fatal(err)
	}
	put(t, c, storage.Tracks, "track_lyrics", api.Track{Id: "track_lyrics", Title: "song"})
	j, err := c.libraryPort.ImportLocalFiles(context.Background(), application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "lyrics-purpose"}, api.ImportLocalFilesRequest{Body: api.LocalFileImport{Purpose: "lyrics", GrantIds: []string{grant.GrantId}}})
	if err != nil {
		t.Fatal(err)
	}
	completed := waitJob(t, c, j.JobId)
	if completed.Status != "succeeded" {
		items, e := c.options.Jobs.ListJobItems(context.Background(), apicore.LocalPrincipal(), j.JobId, api.JobItemQuery{})
		t.Fatalf("%s: %+v %v", completed.Status, items, e)
	}
	snap, err := c.options.Repository.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if _, ok := snap.Get(storage.Lyrics, "track_lyrics"); !ok {
		t.Fatal("lyrics purpose was not imported")
	}
}

func TestLyricsCommittedUploadAndExport(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	user := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "lyrics-upload-create"}
	data := []byte("exported lyrics")
	hash := hashBytes(data)
	put(t, c, storage.Tracks, "track_lyrics", api.Track{Id: "track_lyrics", Title: "song"})
	u, err := c.upload.CreateUpload(ctx, user, api.CreateUploadRequest{Body: api.UploadCreate{Purpose: "lyrics", ContentType: "text/plain", Sha256: hash, ByteSize: strconv.Itoa(len(data))}})
	if err != nil {
		t.Fatal(err)
	}
	user.RequestID = "lyrics-upload-write"
	_, err = c.upload.WriteUpload(uploadservice.WithUploadBody(ctx, bytes.NewReader(data)), user, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: strconv.Itoa(len(data))}})
	if err != nil {
		t.Fatal(err)
	}
	user.RequestID = "lyrics-upload-commit"
	_, err = c.upload.CommitUpload(ctx, user, api.CommitUploadRequest{Path: api.CommitUploadPath{Id: u.UploadId}, Body: api.UploadCommit{Sha256: hash, ExpectedByteSize: strconv.Itoa(len(data))}})
	if err != nil {
		t.Fatal(err)
	}
	user.RequestID = "lyrics-upload-import"
	j, err := c.lyrics.ImportLyrics(ctx, user, api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{{UploadId: u.UploadId, TrackId: "track_lyrics"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if job := waitJob(t, c, j.JobId); job.Status != "succeeded" {
		t.Fatalf("import: %+v", job)
	}
	user.RequestID = "lyrics-export"
	out, err := c.libraryPort.ExportLyrics(ctx, user, api.ExportLyricsRequest{Path: api.ExportLyricsPath{Id: "track_lyrics"}})
	if err != nil {
		t.Fatal(err)
	}
	var input api.ReadMediaRequest
	input.Path.Id = out.AssetId
	input.Path.RenditionId = "original"
	leaseURL, err := url.Parse(out.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	token := leaseURL.Query().Get("lease")
	input.Query = &api.ReadMediaQuery{Lease: &token}
	raw, _ := json.Marshal(input)
	opened, err := c.current().Media.Open(ctx, &apicore.Request{OperationID: "readMedia", Principal: user.Principal, Input: raw})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(opened.Content)
	opened.Close()
	if err != nil || !bytes.Equal(b, data) {
		t.Fatal("export bytes differ")
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = c.current().Media.Open(ctx, &apicore.Request{OperationID: "readMedia", Principal: user.Principal, Input: raw}); err == nil {
		t.Fatal("export lease survived Close")
	}
}

func TestGrantIssuerNewLibraryRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	now := time.Now()
	c := fixtureRuntime(t, Runtime{}, func(o *Options) { o.FileDialog = directoryDialog(root); o.Clock = func() time.Time { return now } })
	ctx := context.Background()
	user := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "select-root"}
	selected, err := c.platform.SelectLocalFiles(ctx, user, api.SelectLocalFilesRequest{Body: api.FileSelectionRequest{Kind: "folder", Purpose: "libraryRoot"}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev := snap.Revision()
	snap.Close()
	user.RequestID = "set-root"
	_, err = c.catalog.SetLibraryRoots(ctx, user, api.SetLibraryRootsRequest{Body: api.LibraryRootsSet{ExpectedRevision: rev, GrantIds: []string{selected.Grants[0].GrantId}}})
	if err != nil {
		t.Fatal(err)
	}
	// Let the selection expire: only the catalogue's current root now authorises imports.
	now = selected.Grants[0].ExpiresAt
	for _, name := range []string{"mtp.flac", "cd.flac"} {
		path := filepath.Join(root, name)
		if err = os.WriteFile(path, []byte("audio"), 0600); err != nil {
			t.Fatal(err)
		}
		id, err := (grantIssuer{c.platform}).IssueFileGrant(ctx, user, []string{path})
		if err != nil {
			t.Fatal(err)
		}
		paths, _, err := (grantResolver{c.platform}).ResolveGrant(ctx, user, id)
		if err != nil || len(paths) != 1 || paths[0] != path {
			t.Fatal("import grant failed")
		}
	}
	if _, err = (grantIssuer{c.platform}).IssueFileGrant(ctx, user, []string{filepath.Join(outside, "audio.flac")}); err == nil {
		t.Fatal("out-of-root import allowed")
	}
}

type directoryDialog string

func (d directoryDialog) Select(context.Context, api.FileSelectionRequest) ([]string, error) {
	return []string{string(d)}, nil
}

func TestLyricsUploadFormat(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ contentType, name string }{{"text/vtt; charset=utf-8", "lyrics.vtt"}, {"application/x-subrip", "lyrics.srt"}, {"application/x-lrc", "lyrics.lrc"}, {"text/plain", "lyrics.txt"}} {
		t.Run(tc.contentType, func(t *testing.T) {
			data := []byte(tc.name)
			caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "create-" + tc.name}
			n := strconv.Itoa(len(data))
			hash := hashBytes(data)
			u, err := c.upload.CreateUpload(ctx, caller, api.CreateUploadRequest{Body: api.UploadCreate{Purpose: "lyrics", ContentType: tc.contentType, ByteSize: n, Sha256: hash}})
			if err != nil {
				t.Fatal(err)
			}
			caller.RequestID = "write-" + tc.name
			_, err = c.upload.WriteUpload(uploadservice.WithUploadBody(ctx, bytes.NewReader(data)), caller, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: n}})
			if err != nil {
				t.Fatal(err)
			}
			caller.RequestID = "commit-" + tc.name
			_, err = c.upload.CommitUpload(ctx, caller, api.CommitUploadRequest{Path: api.CommitUploadPath{Id: u.UploadId}, Body: api.UploadCommit{ExpectedByteSize: n, Sha256: hash}})
			if err != nil {
				t.Fatal(err)
			}
			file, err := (lyricsFiles{c}).Read(ctx, caller, "upload", u.UploadId)
			if err != nil || file.Name != tc.name || !bytes.Equal(file.Text, data) {
				t.Fatalf("format: %+v %v", file, err)
			}
		})
	}
}
