package deviceservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grandcat/zeroconf"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/uxsync"
)

// PinningClient never follows redirects or uses environment HTTP proxies.
// The initial certificate fetch sends no application data. Every HTTP request
// then verifies the supplied SPKI pin, including on newly opened connections.
type PinningClient struct{}

type peerResponseError struct {
	failure *apicore.APIError
	status  int
}

func (e *peerResponseError) Error() string { return e.failure.Error() }
func (e *peerResponseError) Unwrap() error { return e.failure }

func NewPinningClient() *PinningClient { return &PinningClient{} }
func fingerprint(cert *x509.Certificate) string {
	h := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(h[:])
}
func (p *PinningClient) Fingerprint(ctx context.Context, address string) (string, error) {
	address, e := normalAddress(address)
	if e != nil {
		return "", e
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}}
	conn, e := d.DialContext(ctx, "tcp", address)
	if e != nil {
		return "", apicore.DependencyUnavailable()
	}
	defer conn.Close()
	state := conn.(*tls.Conn).ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return "", apicore.PreconditionFailed()
	}
	return fingerprint(state.PeerCertificates[0]), nil
}
func (p *PinningClient) request(ctx context.Context, address, pin, method, path string, input, output any) error {
	address, e := normalAddress(address)
	if e != nil {
		return e
	}
	if len(pin) != 43 {
		return apicore.InvalidRequest()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var body io.Reader
	if input != nil {
		body = bytes.NewReader(raw(input))
	}
	req, e := http.NewRequestWithContext(ctx, method, "https://"+address+path, body)
	if e != nil {
		return failure(e)
	}
	req.Header.Set("Content-Type", "application/json")
	nonce := sha256.Sum256([]byte(pin + path + string(raw(input))))
	req.Header.Set("X-Request-ID", "peer_"+base64.RawURLEncoding.EncodeToString(nonce[:]))
	resp, e := p.DoPinned(req, pin)
	if e != nil {
		return failure(e)
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if e != nil || len(data) > 1<<20 {
		return apicore.DependencyUnavailable()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var response api.FailureResponse
		if json.Unmarshal(data, &response) != nil {
			return apicore.DependencyUnavailable()
		}
		constructor, known := apicore.ErrorConstructors[string(response.Error.Code)]
		if !known {
			return apicore.DependencyUnavailable()
		}
		mapped := constructor()
		mapped.Retryable = response.Error.Retryable
		if response.Error.Details != nil {
			mapped.Details = response.Error.Details
		}
		if response.Error.CurrentRevision != nil {
			mapped.CurrentRevision = *response.Error.CurrentRevision
		}
		if response.Error.ResourceId != nil {
			mapped.ResourceID = *response.Error.ResourceId
		}
		if response.Error.RequiredCapability != nil {
			mapped.RequiredCapability = *response.Error.RequiredCapability
		}
		if response.Error.RetryAfterMilliseconds != nil {
			mapped.RetryAfter = time.Duration(*response.Error.RetryAfterMilliseconds) * time.Millisecond
		}
		return &peerResponseError{failure: mapped, status: resp.StatusCode}
	}
	if json.Unmarshal(data, output) != nil {
		return apicore.DependencyUnavailable()
	}
	return nil
}

// DoPinned sends a request with per-peer SPKI verification and no redirects or proxies.
// The returned body owns the transport and must be closed by the caller.
func (p *PinningClient) DoPinned(req *http.Request, pin string) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil || len(pin) != 43 {
		return nil, apicore.InvalidRequest()
	}
	if _, err := normalAddress(req.URL.Host); err != nil {
		return nil, err
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 || fingerprint(state.PeerCertificates[0]) != pin {
			return apicore.PreconditionFailed()
		}
		return nil
	}}}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, err
	}
	response.Body = &pinnedBody{ReadCloser: response.Body, transport: transport}
	return response, nil
}

type pinnedBody struct {
	io.ReadCloser
	transport *http.Transport
}

func (b *pinnedBody) Close() error {
	err := b.ReadCloser.Close()
	b.transport.CloseIdleConnections()
	return err
}

func (p *PinningClient) Identity(ctx context.Context, address, pin string) (api.Identity, error) {
	var out api.GetIdentityResponse
	e := p.request(ctx, address, pin, http.MethodGet, "/v1/identity", nil, &out)
	return out.Result, e
}
func (p *PinningClient) Redeem(ctx context.Context, address, pin string, r api.PairingRedeem) (Peer, error) {
	identity, e := p.Identity(ctx, address, pin)
	if e != nil {
		return Peer{}, e
	}
	var credential api.DeviceCredential
	if isCode(r.Secret) {
		var session api.StartPairingSessionResponse
		e = p.request(ctx, address, pin, http.MethodPost, "/v1/pairing/sessions", api.PairingStart{InvitationId: &r.InvitationId, Candidate: r.Candidate, Nonce: r.Nonce}, &session)
		if e != nil {
			return Peer{}, e
		}
		var result api.ConfirmPairingSessionResponse
		waitCtx, cancel := context.WithDeadline(ctx, session.Result.ExpiresAt)
		defer cancel()
		delay := 100 * time.Millisecond
		for {
			e = p.request(waitCtx, address, pin, http.MethodPost, "/v1/pairing/sessions/"+session.Result.SessionId+"/confirm", api.PairingConfirm{SessionId: session.Result.SessionId, Code: r.Secret, ReplacementToken: r.ReplacementToken}, &result)
			var responseError *peerResponseError
			if !errors.As(e, &responseError) || responseError.failure.Code != "resource_busy" || responseError.status != http.StatusConflict {
				break
			}
			timer := time.NewTimer(delay)
			select {
			case <-waitCtx.Done():
				timer.Stop()
				return Peer{}, failure(waitCtx.Err())
			case <-timer.C:
			}
			delay = min(delay*2, time.Second)
		}
		credential = result.Result
	} else {
		var result api.RedeemPairingInvitationResponse
		e = p.request(ctx, address, pin, http.MethodPost, "/v1/pairing/redeem", r, &result)
		credential = result.Result
	}
	return Peer{Identity: identity, Credential: credential}, e
}
func isCode(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// MDNSDiscoverer uses the public uxsync normaliser and the same service type,
// without the legacy fallback browser that can outlive the requested deadline.
type MDNSDiscoverer struct{}

func (MDNSDiscoverer) Discover(ctx context.Context, timeout time.Duration) ([]Host, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resolver, e := zeroconf.NewResolver(nil)
	if e != nil {
		return nil, e
	}
	entries := make(chan *zeroconf.ServiceEntry)
	if e = resolver.Browse(ctx, uxsync.MDNSServiceType, uxsync.MDNSDomain, entries); e != nil {
		return nil, e
	}
	found := map[string]Host{}
	collect := func() []Host {
		out := make([]Host, 0, len(found))
		for _, h := range found {
			out = append(out, h)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
		return out
	}
	for {
		select {
		case <-ctx.Done():
			// The browse timeout expiring is the normal end of a discovery
			// scan, not a failure: the hosts collected so far are the result.
			// Only a cancellation of the caller's context is an error.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return collect(), nil
			}
			return collect(), ctx.Err()
		case entry, ok := <-entries:
			if !ok {
				return collect(), nil
			}
			if entry == nil {
				continue
			}
			wire := uxsync.MDNSServiceEntry{Instance: entry.Instance, HostName: entry.HostName, Port: entry.Port, Text: entry.Text}
			for _, ip := range entry.AddrIPv4 {
				wire.AddrIPv4 = append(wire.AddrIPv4, ip.String())
			}
			for _, ip := range entry.AddrIPv6 {
				wire.AddrIPv6 = append(wire.AddrIPv6, ip.String())
			}
			peer := uxsync.NormaliseMDNSPeer(wire)
			if peer.DeviceID == "" || peer.Host == "" {
				continue
			}
			pin := mdnsPin(entry.Text)
			if pin == "" {
				// A re-announcement without a pin must not erase the pin an
				// earlier announcement of the same device supplied.
				pin = found[peer.DeviceID].Fingerprint
			}
			found[peer.DeviceID] = Host{DeviceID: peer.DeviceID, DisplayName: peer.DisplayName, Address: net.JoinHostPort(peer.Host, strconv.Itoa(peer.Port)), Fingerprint: pin, Roles: append([]string{}, peer.Roles...)}
		}
	}
}

// MDNSText advertises a pin as a discovery hint, never as a trust anchor.
func MDNSText(info uxsync.MDNSAdvertiseInfo, identity TLSIdentity) ([]string, error) {
	if identity == nil {
		return nil, apicore.DependencyUnavailable()
	}
	pin := identity.SPKIFingerprint()
	if len(pin) != 43 {
		return nil, apicore.DependencyUnavailable()
	}
	decoded, e := base64.RawURLEncoding.DecodeString(pin)
	if e != nil || len(decoded) != sha256.Size {
		return nil, apicore.DependencyUnavailable()
	}
	return append(uxsync.BuildMDNSText(info), "spki="+pin), nil
}
func mdnsPin(text []string) string {
	for _, txt := range text {
		if pin, ok := strings.CutPrefix(txt, "spki="); ok && pin != "" {
			return pin
		}
	}
	return ""
}
func AdvertiseMDNS(info uxsync.MDNSAdvertiseInfo, port int, identity TLSIdentity) (*zeroconf.Server, error) {
	text, e := MDNSText(info, identity)
	if e != nil {
		return nil, e
	}
	name := strings.TrimSpace(info.DisplayName)
	if name == "" {
		name = "UX Music"
	}
	return zeroconf.Register(name, uxsync.MDNSServiceType, uxsync.MDNSDomain, port, text, nil)
}
