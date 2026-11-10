// Package invoke calls contract operations over the product's local IPC socket
// and validates every response against the OpenAPI schema embedded in the registry.
package invoke

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

// Invoker sends calls to one IPC socket.
type Invoker struct {
	ops    map[string]registry.Operation
	doc    *openapi3.T
	client *http.Client
	seq    atomic.Uint64
	nonce  string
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
		ops:    ops,
		doc:    doc,
		client: &http.Client{Transport: transport, Timeout: requestTimeout},
		nonce:  hex.EncodeToString(nonce[:]),
	}, nil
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
	res := Result{OperationID: operationID, Outcome: OutcomeFail}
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
	target := socketBaseURL + path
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
