package syncrunner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// PinnedClient verifies the supplied peer SPKI pin for every connection.
type PinnedClient interface {
	DoPinned(*http.Request, string) (*http.Response, error)
}

type SecretStore interface{ Get(string) ([]byte, error) }
type PeerClientOptions struct {
	Repository repository.Repository
	Client     PinnedClient
	Secrets    SecretStore
	Clock      func() time.Time
}
type PeerClient struct {
	options   PeerClientOptions
	schemas   map[string]*openapi3.SchemaRef
	schemaErr error
	// fallbackSeq makes generated request IDs unique per call.
	fallbackSeq atomic.Uint64
}

var _ PeerSync = (*PeerClient)(nil)

func NewPeerClient(o PeerClientOptions) *PeerClient {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	p := &PeerClient{options: o}
	spec, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	p.schemaErr = e
	if e == nil {
		p.schemas = spec.Components.Schemas
	}
	return p
}
func (p *PeerClient) request(ctx context.Context, peer string, c application.Caller, method, path, operation string, input any, stream io.Reader, length int64, offset string, out any) error {
	if p.options.Repository == nil || p.options.Secrets == nil || p.schemaErr != nil {
		return apicore.DependencyUnavailable()
	}
	snap, e := p.options.Repository.Snapshot(ctx)
	if e != nil {
		return failure(e)
	}
	key, found, e := peerKey(snap, peer)
	if e != nil {
		snap.Close()
		return e
	}
	if found {
		peer = key
	}
	record, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, peer)
	if e != nil {
		snap.Close()
		return e
	}
	credential, has, e := read[api.CredentialRecord](snap, storage.Credentials, peer)
	snap.Close()
	if e != nil {
		return e
	}
	if !ok || record.DeviceId != peer || len(record.Reachability.Addresses) == 0 || record.Reachability.SpkiFingerprint == nil || !has || credential.DeviceId != peer || credential.NeedsPairing || credential.RevokedAt != nil || !credential.ExpiresAt.After(p.options.Clock()) {
		return apicore.PermissionDenied()
	}
	pin := *record.Reachability.SpkiFingerprint
	if b, e := base64.RawURLEncoding.DecodeString(pin); e != nil || len(b) != sha256.Size {
		return apicore.PreconditionFailed()
	}
	address := record.Reachability.Addresses[0]
	address = strings.TrimPrefix(address, "https://")
	host, port, e := net.SplitHostPort(address)
	if e != nil || host == "" || strings.ContainsAny(address, "/?#@\\\r\n") {
		return apicore.InvalidRequest()
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return apicore.InvalidRequest()
	}
	token, e := p.options.Secrets.Get(credential.SecretRef)
	if e != nil || len(token) == 0 {
		return apicore.DependencyUnavailable()
	}
	var transport *http.Transport
	var client *http.Client
	if p.options.Client == nil {
		transport = &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 15 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return apicore.PreconditionFailed()
			}
			hash := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if base64.RawURLEncoding.EncodeToString(hash[:]) != pin {
				return apicore.PreconditionFailed()
			}
			return nil
		}}}
		client = &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	var body io.Reader
	if stream != nil {
		body = stream
	} else if input != nil {
		body = bytes.NewReader(raw(input))
	}
	req, e := http.NewRequestWithContext(ctx, method, "https://"+address+path, body)
	if e != nil {
		return apicore.InvalidRequest()
	}
	if stream != nil {
		req.ContentLength = length
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Upload-Offset", offset)
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	requestID := c.RequestID
	if requestID == "" {
		// The fallback must still be unique per request: the peer treats
		// X-Request-ID as an idempotency key, so a deterministic per-(peer, path)
		// value would make a second, distinct write to the same path replay the
		// first one's receipt and silently drop the write.
		requestID = "sync_auto_" + digest([]string{peer, path, number(uint64(p.options.Clock().UnixNano())), number(p.fallbackSeq.Add(1))})
	}
	req.Header.Set("X-Request-ID", requestID)
	req.Header.Set("Authorization", "Bearer "+string(token))
	if transport != nil {
		defer transport.CloseIdleConnections()
	}
	var response *http.Response
	if p.options.Client != nil {
		ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
		defer cancel()
		response, e = p.options.Client.DoPinned(req.WithContext(ctx), pin)
	} else {
		response, e = client.Do(req)
	}
	if e != nil {
		if ctx.Err() != nil {
			return failure(ctx.Err())
		}
		return apicore.DependencyUnavailable()
	}
	defer response.Body.Close()
	data, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if e != nil || len(data) > 1<<20 {
		return apicore.DependencyUnavailable()
	}
	var decoded any
	if json.Unmarshal(data, &decoded) != nil {
		return apicore.DependencyUnavailable()
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if p.schemas["FailureResponse"].Value.VisitJSON(decoded) != nil {
			return apicore.DependencyUnavailable()
		}
		var f api.FailureResponse
		if json.Unmarshal(data, &f) != nil {
			return apicore.DependencyUnavailable()
		}
		return peerFailure(f)
	}
	schema := strings.ToUpper(operation[:1]) + operation[1:] + "Response"
	if p.schemas[schema] == nil || p.schemas[schema].Value.VisitJSON(decoded) != nil {
		return apicore.DependencyUnavailable()
	}
	var envelope struct {
		Operation string          `json:"operation"`
		RequestID string          `json:"requestId"`
		Result    json.RawMessage `json:"result"`
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.Operation != operation || envelope.RequestID != requestID || json.Unmarshal(envelope.Result, out) != nil {
		return apicore.DependencyUnavailable()
	}
	return nil
}

// peerFailure converts a peer's failure response. Details is set only when present: a nil
// *ErrorDetails stored in the any field would serialise as "details": null, which the
// ApiError contract rejects, so the job could not be finished with the peer's error code.
func peerFailure(f api.FailureResponse) *apicore.APIError {
	e := &apicore.APIError{Code: string(f.Error.Code), Message: f.Error.Message, Retryable: f.Error.Retryable}
	if f.Error.Details != nil {
		e.Details = *f.Error.Details
	}
	return e
}

func queryString(q any) string {
	if q == nil {
		return ""
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw(q), &values) != nil {
		return ""
	}
	params := url.Values{}
	for key, b := range values {
		var v any
		_ = json.Unmarshal(b, &v)
		switch x := v.(type) {
		case string:
			params.Set(key, x)
		case float64:
			params.Set(key, strconv.FormatFloat(x, 'f', -1, 64))
		}
	}
	if len(params) == 0 {
		return ""
	}
	return "?" + params.Encode()
}
func (p *PeerClient) CreateSyncSnapshot(ctx context.Context, peer string, c application.Caller, r api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	var out api.SyncSnapshot
	e := p.request(ctx, peer, c, "POST", "/v1/sync/snapshots", "createSyncSnapshot", r.Body, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) ReadSyncSnapshot(ctx context.Context, peer string, c application.Caller, r api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	var out api.SyncSnapshotPage
	e := p.request(ctx, peer, c, "GET", "/v1/sync/snapshots/"+url.PathEscape(r.Path.Id)+queryString(r.Query), "readSyncSnapshot", nil, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) ListSyncChanges(ctx context.Context, peer string, c application.Caller, r api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	var out api.SyncChangePage
	e := p.request(ctx, peer, c, "GET", "/v1/sync/changes"+queryString(r.Query), "listSyncChanges", nil, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) ImportSyncChanges(ctx context.Context, peer string, c application.Caller, r api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	var out api.SyncImportResult
	e := p.request(ctx, peer, c, "POST", "/v1/sync/imports", "importSyncChanges", r.Body, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) AckSyncChanges(ctx context.Context, peer string, c application.Caller, r api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	var out api.MutationReceipt
	e := p.request(ctx, peer, c, "POST", "/v1/sync/acks", "ackSyncChanges", r.Body, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) CreateUpload(ctx context.Context, peer string, c application.Caller, r api.CreateUploadRequest) (api.Upload, error) {
	var out api.Upload
	e := p.request(ctx, peer, c, "POST", "/v1/uploads", "createUpload", r.Body, nil, 0, "", &out)
	return out, e
}
func (p *PeerClient) WriteUpload(ctx context.Context, peer string, c application.Caller, r api.WriteUploadRequest, body io.Reader) (api.UploadOffset, error) {
	var out api.UploadOffset
	n, e := strconv.ParseInt(r.Transfer.ByteSize, 10, 64)
	if e != nil || n < 0 {
		return out, apicore.InvalidRequest()
	}
	e = p.request(ctx, peer, c, "PUT", "/v1/uploads/"+url.PathEscape(r.Path.Id)+"/content", "writeUpload", nil, body, n, r.Transfer.Offset, &out)
	if e != nil {
		return out, e
	}
	// net/http sends exactly ContentLength bytes from an untyped reader, so a
	// longer stream would be silently truncated. Probe for leftover bytes and
	// report the mismatch instead of letting the upload be committed short.
	var probe [1]byte
	if read, _ := body.Read(probe[:]); read > 0 {
		return out, apicore.DependencyUnavailable()
	}
	return out, nil
}
func (p *PeerClient) CommitUpload(ctx context.Context, peer string, c application.Caller, r api.CommitUploadRequest) (api.Asset, error) {
	var out api.Asset
	e := p.request(ctx, peer, c, "POST", "/v1/uploads/"+url.PathEscape(r.Path.Id)+"/commit", "commitUpload", r.Body, nil, 0, "", &out)
	return out, e
}
