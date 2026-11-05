package mediadownloads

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
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// PinnedClient verifies the supplied peer SPKI pin for every connection.
type PinnedClient interface {
	DoPinned(*http.Request, string) (*http.Response, error)
}

type SecretStore interface{ Get(string) ([]byte, error) }
type PeerOptions struct {
	Repository repository.Repository
	Client     PinnedClient
	Secrets    SecretStore
}
type HTTPSPeerMedia struct{ o PeerOptions }

func NewHTTPSPeerMedia(o PeerOptions) *HTTPSPeerMedia { return &HTTPSPeerMedia{o: o} }

// Each request uses a fresh pinned transport. Redirects and environment proxies
// are disabled so neither credentials nor lease secrets cross origins.
func (p *HTTPSPeerMedia) request(ctx context.Context, device, method, path string, body []byte, offset int64, etag string) (*http.Response, error) {
	if p.o.Repository == nil || p.o.Secrets == nil {
		return nil, apicore.DependencyUnavailable()
	}
	snap, e := p.o.Repository.Snapshot(ctx)
	if e != nil {
		return nil, failure(e)
	}
	peer, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, device)
	credential, has, ce := read[api.CredentialRecord](snap, storage.Credentials, device)
	snap.Close()
	if e != nil || ce != nil {
		return nil, apicore.InternalError()
	}
	if !ok || !has || len(peer.Reachability.Addresses) == 0 || peer.Reachability.SpkiFingerprint == nil {
		return nil, apicore.DependencyUnavailable()
	}
	address := peer.Reachability.Addresses[0]
	host, port, e := net.SplitHostPort(address)
	n, pe := strconv.Atoi(port)
	if e != nil || pe != nil || host == "" || n < 1 || n > 65535 || strings.ContainsAny(host, "/?#@\\") {
		return nil, apicore.InvalidRequest()
	}
	pin := *peer.Reachability.SpkiFingerprint
	b, e := base64.RawURLEncoding.DecodeString(pin)
	if e != nil || len(b) != sha256.Size {
		return nil, apicore.InvalidRequest()
	}
	u, e := url.Parse(path)
	if e != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/v1/") || u.Fragment != "" {
		return nil, apicore.PreconditionFailed()
	}
	token, e := p.o.Secrets.Get(credential.SecretRef)
	if e != nil || len(token) == 0 {
		return nil, apicore.DependencyUnavailable()
	}
	var transport *http.Transport
	var client *http.Client
	if p.o.Client == nil {
		transport = &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return apicore.PreconditionFailed()
			}
			sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if base64.RawURLEncoding.EncodeToString(sum[:]) != pin {
				return apicore.PreconditionFailed()
			}
			return nil
		}}}
		client = &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	request, e := http.NewRequestWithContext(ctx, method, "https://"+address+path, bytes.NewReader(body))
	if e != nil {
		if transport != nil {
			transport.CloseIdleConnections()
		}
		return nil, apicore.InvalidRequest()
	}
	request.Header.Set("Authorization", "Bearer "+string(token))
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("X-Request-ID", "media_"+digest(append([]byte(device+path), body...)))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if offset > 0 {
		request.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		request.Header.Set("If-Range", etag)
	}
	var response *http.Response
	if p.o.Client != nil {
		response, e = p.o.Client.DoPinned(request, pin)
	} else {
		response, e = client.Do(request)
	}
	if e != nil {
		if transport != nil {
			transport.CloseIdleConnections()
		}
		if ctx.Err() != nil {
			return nil, failure(ctx.Err())
		}
		return nil, apicore.DependencyUnavailable()
	}
	if transport != nil {
		response.Body = &transportBody{ReadCloser: response.Body, transport: transport}
	}
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		response.Body.Close()
		return nil, apicore.DependencyUnavailable()
	}
	return response, nil
}

type transportBody struct {
	io.ReadCloser
	transport *http.Transport
}

func (b *transportBody) Close() error {
	e := b.ReadCloser.Close()
	b.transport.CloseIdleConnections()
	return e
}
func (p *HTTPSPeerMedia) Resolve(ctx context.Context, device, track string) (api.MediaReady, error) {
	return p.ResolveProfile(ctx, device, track, "original")
}
func (p *HTTPSPeerMedia) ResolveProfile(ctx context.Context, device, track, profile string) (api.MediaReady, error) {
	var resource api.MediaResource
	resource.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: track})
	request := api.MediaResolve{AcceptedProfiles: []string{profile}, Purpose: "download", Resource: resource}
	for {
		response, e := p.request(ctx, device, http.MethodPost, "/v1/media-resolutions", raw(request), 0, "")
		if e != nil {
			return api.MediaReady{}, e
		}
		b, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		response.Body.Close()
		if e != nil || len(b) > 1<<20 {
			return api.MediaReady{}, apicore.DependencyUnavailable()
		}
		var out struct {
			Result api.MediaResolution `json:"result"`
		}
		if json.Unmarshal(b, &out) != nil {
			return api.MediaReady{}, apicore.DependencyUnavailable()
		}
		kind, e := out.Result.Discriminator()
		if e == nil && kind == "preparing" {
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return api.MediaReady{}, failure(ctx.Err())
			case <-timer.C:
				continue
			}
		}
		if e != nil || kind != "ready" {
			return api.MediaReady{}, apicore.DependencyUnavailable()
		}
		ready, e := out.Result.AsMediaReady()
		if e != nil || ready.Profile != profile {
			return ready, apicore.DependencyUnavailable()
		}
		return ready, nil
	}
}
func (p *HTTPSPeerMedia) Read(ctx context.Context, device string, media api.MediaReady, offset int64) (io.ReadCloser, error) {
	size, e := number(media.ByteSize)
	if e != nil || offset < 0 || uint64(offset) > size {
		return nil, apicore.InvalidRequest()
	}
	response, e := p.request(ctx, device, http.MethodGet, media.Lease.Url, nil, offset, media.Etag)
	if e != nil {
		return nil, e
	}
	valid := response.Header.Get("ETag") == media.Etag && response.ContentLength == int64(size)-offset
	if offset > 0 {
		valid = valid && response.StatusCode == http.StatusPartialContent && response.Header.Get("Content-Range") == "bytes "+strconv.FormatInt(offset, 10)+"-"+strconv.FormatUint(size-1, 10)+"/"+media.ByteSize
	} else {
		valid = valid && response.StatusCode == http.StatusOK
	}
	if !valid {
		response.Body.Close()
		return nil, apicore.PreconditionFailed()
	}
	return response.Body, nil
}

var _ PeerMedia = (*HTTPSPeerMedia)(nil)
