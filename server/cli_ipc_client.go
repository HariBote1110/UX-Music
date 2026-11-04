package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/phase3adapters"
)

func openCLITransport(ctx context.Context) (cliTransport, func(), error) {
	dir := config.GetUserDataPath()
	release, err := instancelock.Acquire(dir, instancelock.Holder{App: "synctest", Mode: "cli"})
	if err == nil {
		runtime, err := NewAPIRuntime(ctx, APIRuntimeOptions{DataDir: dir, Headless: true, Phase3: phase3adapters.Options{Network: cliNetworkProbe{}}})
		if err != nil {
			release()
			return nil, nil, err
		}
		return runtime, func() { runtime.Close(); release() }, nil
	}
	var conflict *instancelock.ConflictError
	if !errors.As(err, &conflict) || conflict.Holder == nil {
		return nil, nil, err
	}
	switch conflict.Holder.Mode {
	case "gui", "serve", "headless":
		client := newCLIIPCClient(filepath.Join(dir, "ipc", "api.sock"))
		return client, client.transport.CloseIdleConnections, nil
	default:
		return nil, nil, err
	}
}

type cliIPCClient struct {
	client    *http.Client
	transport *http.Transport
}

func newCLIIPCClient(path string) *cliIPCClient {
	transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
		if err != nil {
			return nil, err
		}
		if err := cliCheckPeer(conn); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}}
	return &cliIPCClient{transport: transport, client: &http.Client{Transport: transport, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Local IPC uses the contract HTTP routes and response envelopes. A failed
// connection must never fall back to a second runtime on the host's repository.
func (c *cliIPCClient) invokeCLI(ctx context.Context, operation, requestID string, input json.RawMessage) (json.RawMessage, error) {
	op, ok := registry.Lookup(operation)
	if !ok {
		return nil, fmt.Errorf("unknown CLI operation %s", operation)
	}
	var request struct {
		Path  map[string]string `json:"path"`
		Query map[string]any    `json:"query"`
		Body  json.RawMessage   `json:"body"`
	}
	if err := json.Unmarshal(input, &request); err != nil {
		return nil, err
	}
	path := op.Path
	for name, value := range request.Path {
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(value))
	}
	query := url.Values{}
	for name, value := range request.Query {
		query.Set(name, fmt.Sprint(value))
	}
	req, err := http.NewRequestWithContext(ctx, op.Method, "http://ipc"+path+"?"+query.Encode(), bytes.NewReader(request.Body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Request-Id", requestID)
	if len(request.Body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("resident host IPC unavailable: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != op.SuccessStatus {
		var failure api.FailureResponse
		if err := json.NewDecoder(response.Body).Decode(&failure); err != nil {
			return nil, fmt.Errorf("resident host IPC HTTP %d: %w", response.StatusCode, err)
		}
		return nil, fmt.Errorf("%s: %s", failure.Error.Code, failure.Error.Message)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	return envelope.Result, nil
}
