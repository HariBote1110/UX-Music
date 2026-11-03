package librarymetadata

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func TestLibraryOnlyReasonMapping(t *testing.T) {
	for _, tc := range []struct {
		reason, want string
		write        bool
	}{
		{"unsupported format", "unsupported format", true},
		{"permission denied", "audio format or file permissions do not permit tag writeback", true},
		{"adapter private error", "file tags are not writable", true},
		{"unsupported format", "writeTagsDisabled", false},
	} {
		t.Run(tc.reason+tc.want, func(t *testing.T) {
			f := setup(t)
			path := filepath.Join(f.dir, "t2.flac")
			d, e := f.tags.Read(testCtx, path)
			if e != nil {
				t.Fatal(e)
			}
			d.UnwritableReason = tc.reason
			if e = os.WriteFile(path, raw(d), 0600); e != nil {
				t.Fatal(e)
			}
			comparison, e := f.s.GetTrackMetadata(testCtx, f.c, api.GetTrackMetadataRequest{Body: api.TrackMetadataQuery{TrackIds: []string{"t2"}}})
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "TrackMetadataSnapshot", comparison)
			want := tc.want
			if !tc.write {
				want = "unsupported format"
			}
			if comparison.Items[0].UnwritableReason == nil || *comparison.Items[0].UnwritableReason != want {
				t.Fatal(comparison)
			}
			items := f.wait(t, f.update(t, []string{"t2"}, tc.write))
			v, e := items[0].Result.AsMetadataUpdateItemResult()
			if e != nil {
				t.Fatal(e)
			}
			if v.LibraryOnlyReason == nil || *v.LibraryOnlyReason != tc.want {
				t.Fatalf("reason=%v want=%s", v.LibraryOnlyReason, tc.want)
			}
			valid(t, "MetadataUpdateItemResult", v)
		})
	}
}
func TestFileTitleComparison(t *testing.T) {
	f := setup(t)
	for _, id := range []string{"t1", "t2"} {
		path := filepath.Join(f.dir, id+".flac")
		d, e := f.tags.Read(testCtx, path)
		if e != nil {
			t.Fatal(e)
		}
		d.Title = "File title"
		d.Album = "File album"
		if e = os.WriteFile(path, raw(d), 0600); e != nil {
			t.Fatal(e)
		}
		q := decode[api.GetTrackMetadataRequest](t, `{"body":{"trackIds":["`+id+`"]}}`)
		v, e := f.s.GetTrackMetadata(testCtx, f.c, q)
		if e != nil {
			t.Fatal(e)
		}
		item := v.Items[0]
		if item.FileTitle == nil || *item.FileTitle != d.Title || item.FileAlbumTitle == nil || *item.FileAlbumTitle != d.Album {
			t.Fatal(item)
		}
		valid(t, "TrackMetadataItem", item)
	}
}
func TestArtworkImportItemResult(t *testing.T) {
	f := setup(t)
	var b bytes.Buffer
	if e := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(f.dir, "art.png")
	if e := os.WriteFile(path, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	f.s.options.Grants = fakeGrants{"art": {path}}
	j, e := f.s.ImportArtwork(testCtx, f.c, api.LocalFileImport{Purpose: "artwork", GrantIds: []string{"art"}})
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 1 || items[0].Result == nil {
		t.Fatal("missing artwork result")
	}
	v, e := items[0].Result.AsArtworkImportItemResult()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "ArtworkImportItemResult", v)
	snap, _ := f.r.Snapshot(testCtx)
	defer snap.Close()
	body, ok := snap.Get(storage.Assets, v.AssetId)
	if !ok {
		t.Fatal("missing asset")
	}
	var asset api.Asset
	json.Unmarshal(body, &asset)
	if v.ArtworkId != "art_"+digest(b.Bytes())[:32] || v.Sha256 != asset.Sha256 || v.ByteSize != asset.ByteSize || v.MediaType != asset.ContentType {
		t.Fatal(v)
	}
}
func TestArtworkClearResult(t *testing.T) {
	f := setup(t)
	q := api.SetAlbumArtworkRequest{Path: api.SetAlbumArtworkPath{Id: "a1"}, Body: api.ArtworkAssignment{ExpectedRevision: "1"}}
	if _, e := f.s.SetAlbumArtwork(testCtx, f.c, q); e == nil {
		t.Fatal("omitted artworkId accepted")
	}
	q.Body.ArtworkId = decode[api.IdPatch](t, `{"kind":"clear"}`)
	j, e := f.s.SetAlbumArtwork(testCtx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	f.wait(t, j)
	snap, _ := f.r.Snapshot(testCtx)
	record, _ := snap.Job(j.JobId)
	snap.Close()
	var done api.Job
	if e = json.Unmarshal(record.Value, &done); e != nil {
		t.Fatal(e)
	}
	v, e := done.Result.AsArtworkAssignmentResult()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "ArtworkAssignmentResult", v)
	var fields map[string]any
	json.Unmarshal(raw(v), &fields)
	if _, ok := fields["artworkId"]; ok {
		t.Fatal("clear includes artworkId")
	}
}
