package contracttest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/server"
)

func (e *endpoint) uploadChunk(t *testing.T, id string, offset int, body []byte) api.UploadOffset {
	t.Helper()
	recordInvocation("writeUpload", e.tr)
	key := fmt.Sprintf("chunk_%d", phase2Requests.Add(1))
	n := fmt.Sprint(len(body))
	off := fmt.Sprint(offset)
	input := map[string]any{"path": map[string]any{"id": id}, "headers": map[string]any{"Upload-Offset": off}, "transfer": map[string]any{"offset": off, "byteSize": n}}
	var r response
	if e.client != nil {
		op := operation(t, "writeUpload")
		path, _ := requestURL(t, op, jsonBytes(t, input))
		req, err := http.NewRequestWithContext(context.Background(), op.Method, e.base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Upload-Offset", off)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer contract")
		req.Header.Set("X-Request-Id", key)
		res, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		validateHTTPResponse(t, "writeUpload", res.StatusCode, raw)
		r = decodeResponse(t, raw, res.StatusCode, false)
	} else {
		raw := jsonBytes(t, nativebridge.InvokeRequest{RequestID: key, OperationID: "writeUpload", Input: jsonBytes(t, input)})
		if e.tr == wails {
			out, err := e.facade.InvokeUpload(context.Background(), string(raw), body)
			if err != nil {
				t.Fatal(err)
			}
			r = validateCompletion(t, "writeUpload", []byte(out))
		} else {
			e.next++
			if status := e.core.InvokeUpload(raw, body, e.next); status != nativebridge.OK {
				t.Fatal(status)
			}
			select {
			case out := <-e.completions:
				r = validateCompletion(t, "writeUpload", out)
			case <-timeAfter():
				t.Fatal("upload completion timed out")
			}
		}
	}
	requireCode(t, r, "")
	return decodeDTO[api.UploadOffset](t, resultDTO(t, r.Result))
}

func decodeDTO[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func timeAfter() <-chan time.Time { return time.After(waitLimit) }

func TestPhase3UploadChunksAndCancel(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{})
			e := newEndpoint(t, f, tr)
			body := []byte("first line\nsecond line\n")
			hash := sha256.Sum256(body)
			create := map[string]any{"body": map[string]any{"purpose": "lyrics", "byteSize": fmt.Sprint(len(body)), "sha256": hex.EncodeToString(hash[:]), "contentType": "text/plain"}}
			u := invoke[api.Upload](t, e, "createUpload", create)
			if got := e.uploadChunk(t, u.UploadId, 0, body[:5]); got.Offset != "5" {
				t.Fatal(got)
			}
			if got := e.uploadChunk(t, u.UploadId, 5, body[5:]); got.Offset != fmt.Sprint(len(body)) {
				t.Fatal(got)
			}
			asset := invoke[api.Asset](t, e, "commitUpload", pathInput(u.UploadId, map[string]any{"expectedByteSize": fmt.Sprint(len(body)), "sha256": hex.EncodeToString(hash[:])}))
			if asset.Sha256 != hex.EncodeToString(hash[:]) || asset.ByteSize != fmt.Sprint(len(body)) {
				t.Fatal("committed bytes differ")
			}
			u = invoke[api.Upload](t, e, "createUpload", create)
			invoke[api.MutationReceipt](t, e, "cancelUpload", pathInput(u.UploadId, map[string]any{"id": u.UploadId}))
		})
	}
}
