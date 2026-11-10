package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

// fileBlobs serves committed originals from plain files keyed by SHA-256.
type fileBlobs map[string]string

func (b fileBlobs) OpenBlob(_ context.Context, sha string) (io.ReadSeekCloser, error) {
	f, err := os.Open(b[sha])
	if err != nil {
		return nil, err
	}
	return f, nil
}
func (b fileBlobs) StatBlob(_ context.Context, sha string) (os.FileInfo, error) {
	return os.Stat(b[sha])
}

// artworkFixture stores one cover image as a blob, without an artwork descriptor.
func artworkFixture(t *testing.T) (*fixture, *Service, []byte, string) {
	t.Helper()
	f := setup(t)
	data := []byte("\x89PNG\r\n\x1a\nartwork-original-bytes")
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	path := filepath.Join(t.TempDir(), "cover.png")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	s := New(Options{Repository: f.repo, Blobs: fileBlobs{sha: path}, Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	t.Cleanup(func() { s.RevokeSubject("dev_one"); s.RevokeSubject("local") })
	return f, s, data, sha
}

func artworkResolve(t *testing.T, artworkID string) api.ResolveMediaRequest {
	t.Helper()
	var resource api.MediaResource
	if e := json.Unmarshal([]byte(`{"kind":"artwork","artworkId":"`+artworkID+`"}`), &resource); e != nil {
		t.Fatal(e)
	}
	return api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "artwork"}}
}

// An imported artwork (importLocalFiles(artwork)) keys its descriptor by ArtworkId.
func TestResolveMediaArtworkImported(t *testing.T) {
	f, s, data, sha := artworkFixture(t)
	artID, assetID := "art_"+sha[:32], "ast_"+sha[:32]
	put(t, f.repo, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: sha, ByteSize: strconv.Itoa(len(data)), ContentType: "image/png"})
	put(t, f.repo, storage.ArtworkDescriptors, artID, api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rend_" + sha[:32], AssetId: assetID, Kind: "original", Sha256: sha, ByteSize: strconv.Itoa(len(data))}}})

	resolved, e := s.ResolveMedia(context.Background(), f.caller, artworkResolve(t, artID))
	if e != nil {
		t.Fatal(e)
	}
	v, e := resolved.AsMediaReady()
	if e != nil || v.Kind != "ready" || v.AssetId != assetID || v.Sha256 != sha || v.Lease.AssetId != assetID {
		t.Fatalf("artwork ready: %+v %v", v, e)
	}
	// The lease must read back the artwork file byte for byte.
	in, _ := json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: assetID, RenditionId: "original"}, Query: &api.ReadMediaQuery{Lease: ptr(secret(t, v.Lease))}})
	opened, e := s.Open(context.Background(), &apicore.Request{OperationID: "readMedia", Principal: f.caller.Principal, Input: in})
	if e != nil {
		t.Fatal(e)
	}
	defer opened.Close()
	got, e := io.ReadAll(opened.Content)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatalf("artwork bytes: len %d want %d err %v", len(got), len(data), e)
	}
}

// A migrated artwork keeps its descriptor under the track ID and uses an asset_ prefix.
func TestResolveMediaArtworkMigrated(t *testing.T) {
	f, s, data, sha := artworkFixture(t)
	artID, assetID := "artwork_"+sha, "asset_"+sha
	put(t, f.repo, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: sha, ByteSize: strconv.Itoa(len(data)), ContentType: "image/png"})
	put(t, f.repo, storage.ArtworkDescriptors, artID, api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rendition_" + sha, AssetId: assetID, Kind: "original", Sha256: sha, ByteSize: strconv.Itoa(len(data))}}})

	resolved, e := s.ResolveMedia(context.Background(), f.caller, artworkResolve(t, artID))
	if e != nil {
		t.Fatal(e)
	}
	v, e := resolved.AsMediaReady()
	if e != nil || v.Kind != "ready" || v.AssetId != assetID || v.Sha256 != sha {
		t.Fatalf("migrated artwork ready: %+v %v", v, e)
	}
}

func TestResolveMediaArtworkUnknownIsNotFound(t *testing.T) {
	f, s, _, _ := artworkFixture(t)
	_, e := s.ResolveMedia(context.Background(), f.caller, artworkResolve(t, "art_"+"00000000000000000000000000000000"))
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "not_found" {
		t.Fatalf("unknown artwork: %v", e)
	}
}

// migratedArtworkFixture stores a migrated artwork the way the migration leaves it: the
// original is a legacy file under Artworks/, mapped by an artworkFile migration row, and
// no blob exists for it.
func migratedArtworkFixture(t *testing.T) (*fixture, *Service, []byte, string) {
	t.Helper()
	f := setup(t)
	data := []byte("\x89PNG\r\n\x1a\nmigrated-artwork-bytes")
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	legacyDir := t.TempDir()
	rel := "Artworks/" + sha + ".png"
	if e := os.MkdirAll(filepath.Join(legacyDir, "Artworks"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(legacyDir, rel), data, 0600); e != nil {
		t.Fatal(e)
	}
	migrationID := "migration_test"
	put(t, f.repo, storage.Migrations, migrationID, api.MigrationCommit{MigrationId: migrationID})
	put(t, f.repo, storage.MigrationIDMappings, migrationID+"/artworkFile:asset_"+sha, api.MigrationIdMapping{Kind: "artworkFile", LegacyKey: "asset_" + sha, MigrationId: migrationID, NewId: rel})
	s := New(Options{Repository: f.repo, Blobs: fileBlobs{}, LegacyDir: legacyDir, Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	t.Cleanup(func() { s.RevokeSubject("dev_one"); s.RevokeSubject("local") })
	return f, s, data, sha
}

// A migrated artwork has no blob; its original is read from the legacy file it is mapped to.
func TestResolveMediaArtworkMigratedWithoutBlob(t *testing.T) {
	f, s, data, sha := migratedArtworkFixture(t)
	artID, assetID := "artwork_"+sha, "asset_"+sha
	put(t, f.repo, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: sha, ByteSize: strconv.Itoa(len(data)), ContentType: "image/png"})
	put(t, f.repo, storage.ArtworkDescriptors, artID, api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rendition_" + sha, AssetId: assetID, Kind: "original", Sha256: sha, ByteSize: strconv.Itoa(len(data))}}})

	resolved, e := s.ResolveMedia(context.Background(), f.caller, artworkResolve(t, artID))
	if e != nil {
		t.Fatal(e)
	}
	v, e := resolved.AsMediaReady()
	if e != nil || v.Kind != "ready" || v.AssetId != assetID || v.Sha256 != sha {
		t.Fatalf("migrated artwork ready: %+v %v", v, e)
	}
	in, _ := json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: assetID, RenditionId: "original"}, Query: &api.ReadMediaQuery{Lease: ptr(secret(t, v.Lease))}})
	opened, e := s.Open(context.Background(), &apicore.Request{OperationID: "readMedia", Principal: f.caller.Principal, Input: in})
	if e != nil {
		t.Fatal(e)
	}
	defer opened.Close()
	got, e := io.ReadAll(opened.Content)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatalf("migrated artwork bytes: len %d want %d err %v", len(got), len(data), e)
	}
}

// An artwork with no file must answer not_found without hashing the audio locators: the
// locator walk cannot find an image, and hashing the library is what made it time out.
func TestResolveMediaArtworkMissingDoesNotHashLibrary(t *testing.T) {
	f := setup(t)
	s := New(Options{Repository: f.repo, Blobs: fileBlobs{}, Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	t.Cleanup(func() { s.RevokeSubject("dev_one"); s.RevokeSubject("local") })
	sha := strings.Repeat("ab", 32)
	artID, assetID := "artwork_"+sha, "asset_"+sha
	put(t, f.repo, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: sha, ByteSize: "10", ContentType: "image/png"})
	put(t, f.repo, storage.ArtworkDescriptors, artID, api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rendition_" + sha, AssetId: assetID, Kind: "original", Sha256: sha, ByteSize: "10"}}})

	_, e := s.ResolveMedia(context.Background(), f.caller, artworkResolve(t, artID))
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "not_found" {
		t.Fatalf("missing artwork: %v", e)
	}
	if n := len(s.files); n != 0 {
		t.Fatalf("missing artwork hashed %d library file(s)", n)
	}
}
