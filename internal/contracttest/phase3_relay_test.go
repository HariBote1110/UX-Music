package contracttest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/relayservice"
	"ux-music-sidecar/server"
)

type phase3PCM struct {
	done chan struct{}
	once sync.Once
}

func (p *phase3PCM) Read([]byte) (int, error) { <-p.done; return 0, io.EOF }
func (p *phase3PCM) Close() error             { p.once.Do(func() { close(p.done) }); return nil }
func (*phase3PCM) Format() relayservice.PCMFormat {
	return relayservice.PCMFormat{SampleRate: 44100, Channels: 2}
}

type phase3Tap struct{}

func (phase3Tap) Open(context.Context, string) (relayservice.PCMSource, error) {
	return &phase3PCM{done: make(chan struct{})}, nil
}

type phase3Frames struct {
	done chan struct{}
	once sync.Once
}

var phase3ADTS = []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x3f, 0xfc, 0, 0}

func (f *phase3Frames) Next(ctx context.Context) ([]byte, error) {
	select {
	case <-f.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Millisecond):
		return append([]byte{}, phase3ADTS...), nil
	}
}
func (f *phase3Frames) Close() error { f.once.Do(func() { close(f.done) }); return nil }

type phase3Encoder struct{}

func (phase3Encoder) Open(context.Context, relayservice.PCMSource) (apihttp.FrameReader, error) {
	return &phase3Frames{done: make(chan struct{})}, nil
}
func relayFixture(t *testing.T, tr transport) (*fixture, *endpoint, string) {
	t.Helper()
	f := newFixture(t, server.APIRuntimeOptions{Verifier: phase2Verifier{}, Phase3: phase3adapters.Options{HostAudio: phase3Tap{}, RelayEncoder: phase3Encoder{}}})
	seedReceiver(t, f, "dev_contract")
	e := newEndpoint(t, f, tr)
	id := invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": api.PlaybackSessionCreate{TargetDeviceId: "dev_contract"}}).SessionId
	return f, e, id
}
func seedReceiver(t *testing.T, f *fixture, id string) {
	t.Helper()
	scopes := []api.FeatureScope{}
	for scope := range devicePrincipal().Scopes {
		scopes = append(scopes, api.FeatureScope(scope))
	}
	put(t, f, entity(t, "devices", id, api.Device{DeviceId: id, DisplayName: "Receiver", Roles: []api.DeviceRoles{"receiver"}, Scopes: scopes, CredentialExpiresAt: fixedTime.Add(24 * 60 * 60 * 1000000000), ReportRelayDeviceIds: []string{}, Revision: "1"}), entity(t, "credentials", id, api.CredentialRecord{DeviceId: id, CredentialGeneration: "1", ExpiresAt: fixedTime.Add(24 * 60 * 60 * 1000000000), Scopes: scopes}))
}
func readRelayBytes(t *testing.T, reader *endpoint, lease api.MediaLease) io.ReadCloser {
	t.Helper()
	recordInvocation("readRelay", reader.tr)
	req, err := http.NewRequestWithContext(context.Background(), "GET", reader.base+lease.Url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer contract")
	reader.client.Timeout = waitLimit
	res, err := reader.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		t.Fatalf("relay stream status=%d", res.StatusCode)
	}
	httpResponseSchema(t, "readRelay", 200, "audio/aac")
	raw := make([]byte, len(phase3ADTS))
	if _, err := io.ReadFull(res.Body, raw); err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(phase3ADTS) {
		t.Fatal("relay frame differs")
	}
	return res.Body
}
func TestPhase3Relay(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "createRelay") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			f, e, id := relayFixture(t, tr)
			if tr != lan {
				t.Run("descriptor", func(t *testing.T) {
					relay := invoke[api.Relay](t, e, "createRelay", map[string]any{"body": api.RelayCreate{SessionId: id, PrimaryReceiverDeviceId: "dev_contract", Source: "hostAudio"}})
					r := e.call(t, "readRelay", "native-descriptor", jsonBytes(t, pathInput(relay.RelayId, nil)))
					if allows(t, tr, "readRelay") {
						t.Error("receiver descriptor exposed on local transport")
					}
					requireCode(t, r, "not_found")
				})
			}
			// readRelay is LAN-only: the receiver device always reads the lease stream over LAN.
			reader := e
			if tr != lan {
				reader = newEndpoint(t, f, lan)
			}
			for _, end := range []string{"stop", "sessionClosed", "revoke"} {
				relay := invoke[api.Relay](t, e, "createRelay", map[string]any{"body": api.RelayCreate{SessionId: id, PrimaryReceiverDeviceId: "dev_contract", Source: "hostAudio"}})
				receiver := newEndpoint(t, f, lan)
				// HTTP bearer requests exchange a receiver descriptor internally and stream ADTS.
				bearerLease := relay.Lease
				bearerLease.Url = operation(t, "readRelay").Path
				bearerLease.Url = strings.ReplaceAll(bearerLease.Url, "{id}", relay.RelayId)
				bearer := readRelayBytes(t, receiver, bearerLease)
				bearer.Close()
				body := readRelayBytes(t, reader, relay.Lease)
				switch end {
				case "stop":
					invoke[api.MutationReceipt](t, e, "stopRelay", pathInput(relay.RelayId, api.RelayIdRequest{Id: relay.RelayId}))
				case "sessionClosed":
					invoke[api.PlaybackSession](t, e, "closePlaybackSession", pathInput(id, api.SessionClose{ExpectedRevision: session(t, e, id).Revision}))
				case "revoke":
					local := e
					if tr == lan {
						local = newEndpoint(t, f, ipc)
					}
					invoke[api.MutationReceipt](t, local, "revokeDevice", pathInput("dev_contract", api.DeviceIdRequest{Id: "dev_contract"}))
				}
				if _, err := io.Copy(io.Discard, body); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("%s stream termination: %v", end, err)
				}
				body.Close()
				if end == "sessionClosed" {
					id = invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": api.PlaybackSessionCreate{TargetDeviceId: "dev_contract"}}).SessionId
				}
			}
		})
	}
}
