// Package invoke calls contract operations over the product's local IPC socket
// and validates every response against the OpenAPI schema embedded in the registry.
package invoke

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"ux-music-sidecar/api/generated/registry"
)

// Outcome is the verdict of one call.
type Outcome string

const (
	OutcomePass        Outcome = "pass"
	OutcomeFail        Outcome = "fail"
	OutcomeUnavailable Outcome = "unavailable"
)

const (
	errCapabilityUnavailable = "capability_unavailable"
	maxBodyBytes             = 16 << 20
	requestTimeout           = 30 * time.Second
	// The host name is not used for routing over a Unix socket; it only has to be a valid URL.
	socketBaseURL = "http://uxm.local"

	// Transport names recorded in Result.Transport and in results.json.
	TransportIPC = "ipc"
	TransportLAN = "lan"
)

// Input is what a caller supplies for one call.
type Input struct {
	PathParams map[string]string
	Query      url.Values
	Body       any
	// Raw, when non-nil, is sent as the request body instead of Body (for upload bytes).
	Raw []byte
	// Headers are extra request headers, such as Upload-Offset.
	Headers map[string]string
}

// Result is the record of one call.
type Result struct {
	OperationID string
	// Transport is TransportIPC or TransportLAN.
	Transport   string
	RequestID   string
	Status      int
	ErrorCode   string
	Outcome     Outcome
	Message     string
	SchemaError string
	// ErrorMessage is the product's error.message from a FailureResponse, verbatim.
	ErrorMessage   string
	TransportError string
	Duration       time.Duration
	Body           []byte
	// Decoded is the JSON body after decoding, nil when the body is not JSON.
	Decoded any
}

// Invoker sends calls to one endpoint: the IPC socket or a pinned LAN origin.
type Invoker struct {
	ops       map[string]registry.Operation
	doc       *openapi3.T
	client    *http.Client
	seq       *atomic.Uint64
	nonce     string
	base      string
	token     string
	transport string
}

// New loads the registry's operations and the embedded OpenAPI document, and
// prepares an HTTP client that dials socketPath.
func New(socketPath string) (*Invoker, error) {
	doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		return nil, fmt.Errorf("load embedded OpenAPI: %w", err)
	}
	ops := make(map[string]registry.Operation, len(registry.Operations))
	for _, op := range registry.Operations {
		ops[op.ID] = op
	}
	var nonce [4]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: requestTimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		DisableKeepAlives: true,
	}
	return &Invoker{
		ops:       ops,
		doc:       doc,
		client:    &http.Client{Transport: transport, Timeout: requestTimeout},
		seq:       new(atomic.Uint64),
		nonce:     hex.EncodeToString(nonce[:]),
		base:      socketBaseURL,
		transport: TransportIPC,
	}, nil
}

// NewLAN returns an invoker for the LAN origin https://<addr>. The server is
// trusted only when its certificate's SPKI SHA-256 equals pin (unpadded base64url);
// no CA chain is checked, and a mismatch fails the handshake before any request is sent.
func NewLAN(addr, pin string) (*Invoker, error) {
	if pin == "" {
		return nil, errors.New("LAN invoker needs an SPKI pin")
	}
	base, err := New("")
	if err != nil {
		return nil, err
	}
	base.base = "https://" + addr
	base.transport = TransportLAN
	base.client = &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			TLSClientConfig:   pinnedTLSConfig(pin),
			DisableKeepAlives: true,
		},
	}
	return base, nil
}

// WithBearer returns a copy of the invoker that sends token as a Bearer credential.
// The receiver is not changed.
func (i *Invoker) WithBearer(token string) *Invoker {
	c := *i
	c.token = token
	return &c
}

// Transport reports which endpoint this invoker calls.
func (i *Invoker) Transport() string { return i.transport }

func pinnedTLSConfig(pin string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Chain verification is replaced by the pin check below; the pin is the only trust anchor.
		InsecureSkipVerify: true, //nolint:gosec // trust is established by the SPKI pin in VerifyPeerCertificate
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("TLS peer presented no certificate")
			}
			got, err := spkiPinFromDER(raw[0])
			if err != nil {
				return err
			}
			if got != pin {
				return fmt.Errorf("SPKI pin mismatch: served %s, expected %s", got, pin)
			}
			return nil
		},
	}
}

// SPKIPin returns the unpadded base64url SHA-256 of the certificate's SubjectPublicKeyInfo.
// It returns "" when der is not a certificate.
func SPKIPin(der []byte) string {
	pin, err := spkiPinFromDER(der)
	if err != nil {
		return ""
	}
	return pin
}

func spkiPinFromDER(der []byte) (string, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", fmt.Errorf("parse served certificate: %w", err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// ServedPin dials addr over TLS without trusting anything and returns the SPKI pin
// of the certificate the server actually presented. It is an assertion helper: a
// published pin must equal this value.
func ServedPin(addr string) (string, error) {
	d := &net.Dialer{Timeout: requestTimeout}
	conn, err := tls.DialWithDialer(d, "tcp", addr, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, //nolint:gosec // read-only probe of the served certificate
	})
	if err != nil {
		return "", err
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", errors.New("TLS peer presented no certificate")
	}
	return spkiPinFromDER(certs[0].Raw)
}

// BuildPath substitutes {name} placeholders with escaped values. A missing or
// unused parameter is an error, so a call cannot silently hit the wrong route.
func BuildPath(template string, params map[string]string) (string, error) {
	var out strings.Builder
	used := map[string]bool{}
	rest := template
	for {
		start := strings.Index(rest, "{")
		if start < 0 {
			out.WriteString(rest)
			break
		}
		end := strings.Index(rest[start:], "}")
		if end < 0 {
			return "", fmt.Errorf("malformed path template %q", template)
		}
		name := rest[start+1 : start+end]
		value, ok := params[name]
		if !ok {
			return "", fmt.Errorf("missing path parameter %q for %s", name, template)
		}
		if value == "" {
			return "", fmt.Errorf("empty path parameter %q for %s", name, template)
		}
		out.WriteString(rest[:start])
		out.WriteString(url.PathEscape(value))
		used[name] = true
		rest = rest[start+end+1:]
	}
	for name := range params {
		if !used[name] {
			return "", fmt.Errorf("unused path parameter %q for %s", name, template)
		}
	}
	return out.String(), nil
}

// Invoke performs one call of the operation and classifies the response.
func (i *Invoker) Invoke(ctx context.Context, operationID string, in Input) Result {
	res := Result{OperationID: operationID, Outcome: OutcomeFail, Transport: i.transport}
	op, ok := i.ops[operationID]
	if !ok {
		res.Message = fmt.Sprintf("unknown operation %q", operationID)
		return res
	}
	path, err := BuildPath(op.Path, in.PathParams)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	target := i.base + path
	if len(in.Query) > 0 {
		target += "?" + in.Query.Encode()
	}
	var body io.Reader
	switch {
	case in.Raw != nil:
		body = bytes.NewReader(in.Raw)
	case in.Body != nil:
		raw, err := json.Marshal(in.Body)
		if err != nil {
			res.Message = "marshal request body: " + err.Error()
			return res
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, op.Method, target, body)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	switch {
	case in.Raw != nil:
		req.Header.Set("Content-Type", "application/octet-stream")
	case in.Body != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range in.Headers {
		req.Header.Set(k, v)
	}
	res.RequestID = i.nextRequestID()
	req.Header.Set("X-Request-Id", res.RequestID)
	if i.token != "" {
		req.Header.Set("Authorization", "Bearer "+i.token)
	}

	started := time.Now()
	resp, err := i.client.Do(req)
	if err != nil {
		res.Duration = time.Since(started)
		res.TransportError = err.Error()
		res.Message = "transport: " + err.Error()
		return res
	}
	defer resp.Body.Close()
	res.Body, err = io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	res.Duration = time.Since(started)
	res.Status = resp.StatusCode
	if err != nil {
		res.TransportError = err.Error()
		res.Message = "read body: " + err.Error()
		return res
	}
	if err := json.Unmarshal(res.Body, &res.Decoded); err != nil {
		res.Decoded = nil
		res.SchemaError = "response body is not JSON: " + err.Error()
	}
	res.ErrorCode, res.ErrorMessage = failureFields(res.Decoded)

	if res.Status == op.SuccessStatus {
		if res.SchemaError == "" {
			if err := i.validate(op, res.Status, res.Decoded); err != nil {
				res.SchemaError = err.Error()
			}
		}
		if res.SchemaError != "" {
			res.Message = "schema violation"
			return res
		}
		res.Outcome = OutcomePass
		res.Message = "ok"
		return res
	}

	// Any other status must be a documented FailureResponse to be meaningful.
	if res.SchemaError == "" {
		if err := i.validate(op, res.Status, res.Decoded); err != nil {
			res.SchemaError = err.Error()
		}
	}
	if res.SchemaError != "" {
		res.Message = fmt.Sprintf("status %d with invalid failure body", res.Status)
		return res
	}
	if res.ErrorCode == errCapabilityUnavailable {
		res.Outcome = OutcomeUnavailable
		res.Message = fmt.Sprintf("status %d: %s", res.Status, res.ErrorCode)
		return res
	}
	res.Message = fmt.Sprintf("unexpected status %d (expected %d, code %q)", res.Status, op.SuccessStatus, res.ErrorCode)
	return res
}

func (i *Invoker) nextRequestID() string {
	return fmt.Sprintf("e2everify-%s-%d", i.nonce, i.seq.Add(1))
}

// failureFields returns error.code and error.message when the decoded body is a FailureResponse.
func failureFields(decoded any) (code, message string) {
	m, ok := decoded.(map[string]any)
	if !ok {
		return "", ""
	}
	e, ok := m["error"].(map[string]any)
	if !ok {
		return "", ""
	}
	code, _ = e["code"].(string)
	message, _ = e["message"].(string)
	return code, message
}

// validate checks decoded against the JSON schema declared for status.
func (i *Invoker) validate(op registry.Operation, status int, decoded any) error {
	pathItem := i.doc.Paths.Value(op.Path)
	if pathItem == nil {
		return fmt.Errorf("path %s not in embedded OpenAPI", op.Path)
	}
	operation := pathItem.GetOperation(op.Method)
	if operation == nil || operation.Responses == nil {
		return fmt.Errorf("%s %s has no responses in embedded OpenAPI", op.Method, op.Path)
	}
	resp := operation.Responses.Status(status)
	if resp == nil {
		resp = operation.Responses.Value("default")
	}
	if resp == nil || resp.Value == nil {
		return fmt.Errorf("status %d not declared for %s", status, op.ID)
	}
	media := resp.Value.Content["application/json"]
	if media == nil || media.Schema == nil || media.Schema.Value == nil {
		return fmt.Errorf("no application/json schema for status %d of %s", status, op.ID)
	}
	return media.Schema.Value.VisitJSON(decoded)
}

// RequiredQueryParams lists the query parameters the embedded OpenAPI marks
// required for the operation. It returns nil for an unknown operation.
func (i *Invoker) RequiredQueryParams(operationID string) []string {
	op, ok := i.ops[operationID]
	if !ok {
		return nil
	}
	pathItem := i.doc.Paths.Value(op.Path)
	if pathItem == nil {
		return nil
	}
	operation := pathItem.GetOperation(op.Method)
	if operation == nil {
		return nil
	}
	var out []string
	for _, ref := range append(append([]*openapi3.ParameterRef{}, pathItem.Parameters...), operation.Parameters...) {
		if ref == nil || ref.Value == nil {
			continue
		}
		if ref.Value.In == "query" && ref.Value.Required {
			out = append(out, ref.Value.Name)
		}
	}
	return out
}
