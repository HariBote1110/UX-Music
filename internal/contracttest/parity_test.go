package contracttest

import (
	"encoding/json"
	"fmt"
	"testing"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func settingsInput(revision string) []byte {
	return []byte(`{"body":{"expectedRevision":"` + revision + `","playback":{"defaultShuffle":{"kind":"set","value":true},"defaultVolume":{"kind":"set","value":0.25}}}}`)
}

func TestTransportParity(t *testing.T) {
	cases := []struct {
		name, id, input, code, reason string
		stale                         bool
		delta                         uint64
		collections                   []string
		eventCount                    int
	}{
		{name: "getSettings", id: "getSettings", input: `{}`},
		{name: "updateSettings", id: "updateSettings", input: string(settingsInput("0")), delta: 1, collections: []string{storage.Settings}, eventCount: 1},
		{name: "staleSettings", id: "updateSettings", input: string(settingsInput("0")), stale: true, code: "revision_conflict"},
		{name: "getIdentity", id: "getIdentity", input: `{}`},
		{name: "listJobs", id: "listJobs", input: `{}`},
		{name: "emptySessions", id: "listPlaybackSessions", input: `{}`},
		{name: "emptyHistory", id: "listPlayHistory", input: `{}`},
		{name: "unknownSession", id: "getPlaybackSession", input: `{"path":{"id":"session_unknown"}}`, code: "not_found"},
		{name: "unknownPlan", id: "getOfflinePlaybackPlan", input: `{"path":{"id":"plan_unknown"}}`, code: "capability_unavailable", reason: "offline_plan_unknown"},
		{name: "unknownJob", id: "getJob", input: `{"path":{"id":"job_unknown"}}`, code: "not_found"},
		{name: "nilPort", id: "listTracks", input: `{}`, code: "capability_unavailable", reason: "missingService"},
		{name: "invalidBody", id: "updateSettings", input: `{"body":{"expectedRevision":false}}`, code: "invalid_request"},
		{name: "headlessGUI", id: "selectLocalFiles", input: `{"body":{"kind":"files","purpose":"import"}}`, code: "capability_unavailable", reason: "headless"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseline []byte
			for _, tr := range transports {
				if !allows(t, tr, tc.id) {
					continue
				}
				t.Run(string(tr), func(t *testing.T) {
					f := newFixture(t, server.APIRuntimeOptions{Headless: true})
					e := newEndpoint(t, f, tr)
					if tc.stale {
						seed := e.call(t, "updateSettings", "stale-seed", settingsInput("0"))
						requireCode(t, seed, "")
					}
					topics := []string{"library", "jobs"}
					if !allows(t, lan, tc.id) {
						topics = append(topics, "local.settings")
					}
					e.subscribe(t, topics)
					before := snapshot(t, f.repo)
					r := e.call(t, tc.id, fmt.Sprintf("parity-%s-%s", tc.name, tr), []byte(tc.input))
					requireCode(t, r, tc.code)
					if tc.code != "" && r.Class != apicore.ErrorConstructors[tc.code]().HTTPStatus()/100 {
						t.Errorf("error status class = %d: %s", r.Class, jsonBytes(t, r))
					}
					if tc.code == "" && r.Class != 2 {
						t.Errorf("success class = %d", r.Class)
					}
					if tc.reason != "" {
						details, ok := r.Error["details"].(map[string]any)
						if !ok || details["reason"] != tc.reason {
							t.Errorf("capability details: %s", jsonBytes(t, r))
						}
					}
					if tc.stale && r.Error["currentRevision"] != fmt.Sprint(before.revision) {
						t.Errorf("missing currentRevision: %s", jsonBytes(t, r))
					}
					if tc.code == "invalid_request" {
						details, ok := r.Error["details"].(map[string]any)
						fields, _ := details["fields"].([]any)
						if !ok || details["kind"] != "validation" || len(fields) == 0 {
							t.Errorf("missing validation details: %s", jsonBytes(t, r))
						}
					}
					if tc.id == "getSettings" || tc.name == "updateSettings" {
						var body struct {
							Revision string `json:"revision"`
							Playback struct {
								DefaultShuffle bool    `json:"defaultShuffle"`
								DefaultVolume  float64 `json:"defaultVolume"`
							} `json:"playback"`
						}
						if err := json.Unmarshal(resultDTO(t, r.Result), &body); err != nil {
							t.Fatal(err)
						}
						wantRevision, wantVolume, wantShuffle := "0", float64(1), false
						if tc.name == "updateSettings" {
							wantRevision, wantVolume, wantShuffle = fmt.Sprint(before.revision+1), 0.25, true
						}
						if body.Revision != wantRevision || body.Playback.DefaultVolume != wantVolume || body.Playback.DefaultShuffle != wantShuffle {
							t.Errorf("settings result: %s", r.Result)
						}
					}
					change := difference(t, before, snapshot(t, f.repo))
					requireCollections(t, change, tc.delta, tc.collections...)
					observed := e.events(t, tc.eventCount)
					if tc.eventCount == 1 {
						var event struct {
							Kind, ResourceId string
						}
						if err := json.Unmarshal(observed[0], &event); err != nil {
							t.Fatal(err)
						}
						if event.Kind != "local.settings.changed" || event.ResourceId != storage.SingletonID {
							t.Errorf("settings event: %s", observed[0])
						}
					}
					outcome := jsonBytes(t, struct {
						Response json.RawMessage   `json:"response"`
						Effect   effect            `json:"effect"`
						Events   []json.RawMessage `json:"events"`
					}{canonicalResponse(t, r), change, observed})
					if baseline == nil {
						baseline = outcome
					} else {
						requireSame(t, string(tr), outcome, baseline)
					}
				})
			}
		})
	}
	t.Run("localEventScope", func(t *testing.T) {
		f := newFixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, lan)
		before := snapshot(t, f.repo)
		result := e.call(t, "subscribeEvents", "forbidden-topic", []byte(`{"query":{"topics":["local.settings"]}}`))
		requireCode(t, result, "permission_denied")
		if result.Class != 4 {
			t.Errorf("local topic status class = %d", result.Class)
		}
		requireNoEffect(t, before, snapshot(t, f.repo))
	})
	// The default device grant deliberately excludes both local management scopes.
	t.Run("principalScopes", func(t *testing.T) {
		device, local := devicePrincipal(), apicore.LocalPrincipal()
		for _, scope := range []string{"local", "devices.manage"} {
			if device.Scopes.Has(scope) || !local.Scopes.Has(scope) {
				t.Errorf("principal scope projection differs for %s", scope)
			}
		}
	})
}
