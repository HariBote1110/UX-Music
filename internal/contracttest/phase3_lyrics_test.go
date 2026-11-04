package contracttest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

func TestPhase3Lyrics(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f, e, track := scannedLibrary(t, tr)
			doc := invoke[api.LyricsDocument](t, e, "getLyrics", pathInput(track.Id, nil))
			invoke[api.LyricsDocument](t, e, "putLyrics", pathInput(track.Id, map[string]any{"expectedRevision": doc.Revision, "format": "plain", "text": map[string]any{"kind": "set", "value": "initial lyrics"}}))
			body := []byte("imported lyrics\n")
			sum := sha256.Sum256(body)
			u := invoke[api.Upload](t, e, "createUpload", map[string]any{"body": api.UploadCreate{Purpose: "lyrics", ByteSize: fmt.Sprint(len(body)), Sha256: hex.EncodeToString(sum[:]), ContentType: "text/plain"}})
			e.uploadChunk(t, u.UploadId, 0, body)
			invoke[api.Asset](t, e, "commitUpload", pathInput(u.UploadId, api.UploadCommit{ExpectedByteSize: fmt.Sprint(len(body)), Sha256: hex.EncodeToString(sum[:])}))
			j := invoke[api.Job](t, e, "importLyrics", map[string]any{"body": api.LyricsImport{Mappings: []api.LyricsTrackMapping{{TrackId: track.Id, UploadId: u.UploadId}}}})
			awaitJob(t, e, j)
			doc = invoke[api.LyricsDocument](t, e, "getLyrics", pathInput(track.Id, nil))
			if doc.Text == nil || *doc.Text != string(body) {
				t.Fatal("lyrics import differs")
			}
			asset := invoke[api.TextAssetDescriptor](t, e, "exportLyrics", pathInput(track.Id, nil))
			// Native callers receive the descriptor; HTTP/IPC consume the same bytes.
			reader := e
			if e.client == nil {
				reader = newEndpoint(t, f, ipc)
			}
			req, err := http.NewRequest("GET", reader.base+asset.Lease.Url, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := reader.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 || string(raw) != string(body) {
				t.Fatalf("export status=%d bytes=%d", res.StatusCode, len(raw))
			}
			httpResponseSchema(t, "readMedia", 200, "application/octet-stream")
		})
	}
}
