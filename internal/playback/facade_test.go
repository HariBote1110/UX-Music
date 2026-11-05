package playback

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestPlaybackFacade(t *testing.T) {
	f := setup(t)
	facade := application.New(application.Deps{Repository: f.repo, Playback: f.c})
	d := must(apicore.NewDispatcher(apicore.Options{ValidateResponses: true, Capabilities: facade}))
	if err := facade.RegisterAll(d); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	invoke := func(op, input string) json.RawMessage {
		t.Helper()
		f.serial++
		res, err := d.Invoke(f.ctx, apicore.Request{OperationID: op, RequestID: fmt.Sprintf("facade_%d", f.serial), Principal: f.caller.Principal, Transport: registry.Bridge, Input: json.RawMessage(input)})
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		seen[op] = true
		return bytes(res.Body)
	}
	var session api.PlaybackSession
	_ = json.Unmarshal(invoke("createPlaybackSession", `{"body":{"targetDeviceId":"dev_host"}}`), &session)
	id := session.SessionId
	path := fmt.Sprintf(`"path":{"id":%q}`, id)
	refresh := func() string {
		var s api.PlaybackSession
		_ = json.Unmarshal(invoke("getPlaybackSession", `{`+path+`}`), &s)
		return s.Revision
	}
	invoke("listPlaybackSessions", `{}`)
	invoke("replaceQueue", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"source":{"kind":"inlineTrackIds","trackIds":["a","b"]}}}`, path, refresh()))
	invoke("getQueue", `{`+path+`}`)
	invoke("editQueue", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"edits":[{"kind":"insert","trackIds":["c"]}]}}`, path, refresh()))
	invoke("setQueuePolicy", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"shuffle":{"kind":"set","value":true}}}`, path, refresh()))
	var a api.EngineAttachment
	_ = json.Unmarshal(invoke("attachPlaybackEngine", `{"body":{"targetDeviceId":"dev_host","engineInstanceId":"engine","bootEpoch":"engine_boot","profile":{"kind":"host","acceptedProfiles":["original"],"supportedActions":["prepare","play","stop"]},"supportedActions":["prepare","play","stop"]}}`), &a)
	session = f.get(id)
	invoke("claimPlaybackTarget", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"expectedAuthorityEpoch":%q,"targetDeviceId":"dev_host","engineInstanceId":"engine","releasePrevious":false}}`, path, session.Revision, session.AuthorityEpoch))
	invoke("setPlaybackOutput", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"outputId":"hostAudio"}}`, path, refresh()))
	invoke("setPlaybackProcessing", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q,"processing":{"equaliser":{"enabled":false,"preampDb":0,"bands":[]},"normalisation":true,"liveCorrection":false,"targetLufs":-14}}}`, path, refresh()))
	invoke("commandPlayback", fmt.Sprintf(`{%s,"body":{"kind":"play","expectedRevision":%q,"idempotencyKey":"facade_play"}}`, path, refresh()))
	invoke("listPlaybackDirectives", `{`+path+`}`)
	session = f.get(id)
	invoke("reportPlaybackEngine", fmt.Sprintf(`{%s,"body":{"kind":"online","reports":[{"kind":"started","engineInstanceId":"engine","authorityEpoch":%q,"deviceSequence":"1"}]}}`, path, session.AuthorityEpoch))
	invoke("appendPlayObservations", `{"body":{"observations":[{"observationId":"facade_obs","originDeviceId":"dev_host","deviceSequence":"1","trackId":"a","occurredAt":"2026-11-03T00:00:00Z","elapsedMilliseconds":1000,"finishReason":"ended"}]}}`)
	invoke("listPlayHistory", `{}`)
	invoke("listOutputs", `{}`)
	invoke("closePlaybackSession", fmt.Sprintf(`{%s,"body":{"expectedRevision":%q}}`, path, refresh()))
	invoke("detachPlaybackEngine", fmt.Sprintf(`{"path":{"id":%q},"body":{"attachmentId":%q,"reason":"test","lastReportSequence":"1"}}`, a.AttachmentId, a.AttachmentId))
	if len(seen) != 19 {
		t.Fatalf("tested %d operations: %v", len(seen), seen)
	}
	spec := must(openapi3.NewLoader().LoadFromData(registry.Spec))
	snap := must(f.repo.Snapshot(f.ctx))
	defer snap.Close()
	for collection, schema := range storage.Schemas {
		if collection == storage.HistoryStream {
			continue
		}
		es, _ := snap.List(collection, repository.ListOptions{Limit: 1000})
		for _, e := range es {
			var v any
			_ = json.Unmarshal(e.Value, &v)
			if err := spec.Components.Schemas[schema].Value.VisitJSON(v); err != nil {
				t.Errorf("stored %s/%s: %v", collection, e.ID, err)
			}
		}
	}
}
