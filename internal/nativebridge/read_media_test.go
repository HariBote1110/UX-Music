package nativebridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/media"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type memSource struct {
	data []byte
	err  error
}

func (m memSource) Open(context.Context, *apicore.Request) (apihttp.Rendition, error) {
	if m.err != nil {
		return apihttp.Rendition{}, m.err
	}
	return apihttp.Rendition{Content: bytes.NewReader(m.data), ETag: `"etag"`, ContentType: "image/png", Close: func() error { return nil }}, nil
}

func headersHandler(context.Context, *apicore.Request) (apicore.Result, error) {
	return apicore.Result{Status: 200, Body: api.MediaHeaders{Etag: `"etag"`, ContentLength: "0", AcceptRanges: "bytes", ContentType: "image/png"}}, nil
}

func readMediaCore(t *testing.T, src apihttp.ByteSource, handler apicore.Handler) *Core {
	t.Helper()
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Register("readMedia", handler); e != nil {
		t.Fatal(e)
	}
	c := NewCore(d, nil, Options{})
	c.SetByteSource(src)
	t.Cleanup(func() { c.Shutdown(time.Second) })
	return c
}

func TestReadMediaReturnsWholeRendition(t *testing.T) {
	data := []byte("0123456789abcdef")
	c := readMediaCore(t, memSource{data: data}, headersHandler)
	got, aerr := c.ReadMedia(context.Background(), []byte(`{"path":{"id":"ast_x","renditionId":"original"}}`))
	if aerr != nil || !bytes.Equal(got, data) {
		t.Fatalf("whole: %q %+v", got, aerr)
	}
}

func TestReadMediaReturnsRequestedRange(t *testing.T) {
	data := []byte("0123456789abcdef")
	c := readMediaCore(t, memSource{data: data}, headersHandler)
	got, aerr := c.ReadMedia(context.Background(), []byte(`{"path":{"id":"ast_x","renditionId":"original"},"headers":{"Range":"bytes=2-5"}}`))
	if aerr != nil || string(got) != "2345" {
		t.Fatalf("range: %q %+v", got, aerr)
	}
}

func TestReadMediaRejectsBadRequest(t *testing.T) {
	c := readMediaCore(t, memSource{data: []byte("x")}, headersHandler)
	_, aerr := c.ReadMedia(context.Background(), []byte(`{"path":{"id":"ast_x"}}`))
	if aerr == nil || aerr.Code != "invalid_request" {
		t.Fatalf("bad request: %+v", aerr)
	}
}

func TestReadMediaRefusesOversizedRendition(t *testing.T) {
	data := make([]byte, MaxReadMediaBytes+1)
	c := readMediaCore(t, memSource{data: data}, headersHandler)
	_, aerr := c.ReadMedia(context.Background(), []byte(`{"path":{"id":"ast_x","renditionId":"original"}}`))
	if aerr == nil || aerr.Code != apicore.PayloadTooLarge().Code {
		t.Fatalf("oversized: %+v", aerr)
	}
}

func TestReadMediaPassesThroughOpenErrors(t *testing.T) {
	c := readMediaCore(t, memSource{err: apicore.NotFound()}, headersHandler)
	_, aerr := c.ReadMedia(context.Background(), []byte(`{"path":{"id":"ast_x","renditionId":"original"}}`))
	if aerr == nil || aerr.Code != "not_found" {
		t.Fatalf("open error: %+v", aerr)
	}
}

// The lease issued by resolveMedia for an artwork must read back the original bytes
// through the bridge byte adapter, whole and as a range.
func TestReadMediaServesArtworkLeaseFromResolveMedia(t *testing.T) {
	data := []byte("\x89PNG\r\n\x1a\nartwork-original-bytes")
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	path := filepath.Join(t.TempDir(), "cover.png")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	repo, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { repo.Close() })
	artID, assetID := "art_"+sha[:32], "ast_"+sha[:32]
	commit(t, repo, storage.Assets, assetID, api.Asset{AssetId: assetID, Sha256: sha, ByteSize: strconv.Itoa(len(data)), ContentType: "image/png"})
	commit(t, repo, storage.ArtworkDescriptors, artID, api.ArtworkDescriptor{ArtworkId: artID, Availability: api.ArtworkAvailability{State: "local"}, Renditions: []api.ArtworkRendition{{RenditionId: "rend_" + sha[:32], AssetId: assetID, Kind: "original", Sha256: sha, ByteSize: strconv.Itoa(len(data))}}})
	svc := media.New(media.Options{Repository: repo, Blobs: fileBlobs{sha: path}, Clock: time.Now})

	var resource api.MediaResource
	if e := json.Unmarshal([]byte(fmt.Sprintf(`{"kind":"artwork","artworkId":%q}`, artID)), &resource); e != nil {
		t.Fatal(e)
	}
	resolved, e := svc.ResolveMedia(context.Background(), application.Caller{Principal: apicore.LocalPrincipal()}, api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "artwork"}})
	if e != nil {
		t.Fatal(e)
	}
	ready, e := resolved.AsMediaReady()
	if e != nil || ready.Kind != "ready" {
		t.Fatalf("resolve: %+v %v", ready, e)
	}
	u, e := url.Parse(ready.Lease.Url)
	if e != nil {
		t.Fatal(e)
	}
	handler := func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		var in api.ReadMediaRequest
		if e := json.Unmarshal(r.Input, &in); e != nil {
			return apicore.Result{}, apicore.InvalidRequest()
		}
		h, e := svc.ReadMedia(ctx, application.Caller{Principal: r.Principal}, in)
		return apicore.Result{Status: 200, Body: h}, e
	}
	c := readMediaCore(t, svc.ByteSource(), handler)
	token := u.Query().Get("lease")
	whole, aerr := c.ReadMedia(context.Background(), []byte(fmt.Sprintf(`{"path":{"id":%q,"renditionId":"original"},"query":{"lease":%q}}`, assetID, token)))
	if aerr != nil || !bytes.Equal(whole, data) {
		t.Fatalf("lease whole: %d bytes %+v", len(whole), aerr)
	}
	slice, aerr := c.ReadMedia(context.Background(), []byte(fmt.Sprintf(`{"path":{"id":%q,"renditionId":"original"},"query":{"lease":%q},"headers":{"Range":"bytes=4-7"}}`, assetID, token)))
	if aerr != nil || !bytes.Equal(slice, data[4:8]) {
		t.Fatalf("lease range: %q %+v", slice, aerr)
	}
}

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

func commit(t *testing.T, repo repository.Repository, collection, id string, v any) {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: collection, ID: id, Value: b}}}); e != nil {
		t.Fatal(e)
	}
}
