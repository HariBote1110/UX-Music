package contracttest

import (
	"context"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/server"
)

type phase3UploadOverride struct{ application.UploadService }

func (phase3UploadOverride) WriteUpload(_ context.Context, _ application.Caller, q api.WriteUploadRequest) (api.UploadOffset, error) {
	return api.UploadOffset{Offset: q.Transfer.ByteSize}, nil
}

type phase3RelayOverride struct{ application.RelayService }

func (phase3RelayOverride) ReadRelay(_ context.Context, _ application.Caller, q api.ReadRelayRequest) (api.RelayStreamDescriptor, error) {
	return api.RelayStreamDescriptor{RelayId: q.Path.Id, Generation: "7", ContentType: "audio/aac"}, nil
}
func TestPhase3StreamPortOverrides(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{Ports: application.Deps{Upload: phase3UploadOverride{}, Relay: phase3RelayOverride{}}})
			e := newEndpoint(t, f, tr)
			if e.uploadChunk(t, "override", 0, []byte("bytes")).Offset != "5" {
				t.Fatal("upload override ignored")
			}
			if e.client == nil {
				r := e.call(t, "readRelay", "override-relay", jsonBytes(t, pathInput("override", nil)))
				requireCode(t, r, "")
				descriptor := decodeDTO[api.RelayStreamDescriptor](t, r.Result)
				if descriptor.Generation != "7" {
					t.Fatal("relay override ignored")
				}
			}
		})
	}
}
