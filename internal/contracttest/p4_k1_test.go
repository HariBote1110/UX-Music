package contracttest

import (
	"bytes"
	"encoding/base64"
	"reflect"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func TestP4K1ControllerSnapshot(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		identity := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
		id := newSession(t, e, identity.DeviceId, []string{"track_a", "track_b", "track_c"})
		s := invoke[map[string]any](t, e, "getPlaybackSession", pathInput(id, nil))
		q := queue(t, e, id)
		if s["currentEntryId"] != q[0].EntryId || s["volume"] != float64(1) {
			t.Fatalf("controller snapshot=%v", s)
		}
		anchor, ok := s["positionAnchor"].(map[string]any)
		if !ok || anchor["playing"] != false || anchor["rate"] != float64(1) {
			t.Fatalf("anchor=%v", anchor)
		}
		page := invoke[api.PlaybackSessionPage](t, e, "listPlaybackSessions", map[string]any{"query": map[string]any{"target": "host"}})
		if len(page.Items) != 1 || page.Items[0].SessionId != id {
			t.Fatalf("host sessions=%v", page.Items)
		}
		if page.Items[0].CurrentEntryId == nil || *page.Items[0].CurrentEntryId != q[0].EntryId {
			t.Fatal("list lost current entry")
		}
		empty := invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": "dev_contract"}})
		if empty.CurrentEntryId != nil {
			t.Fatal("empty session has a current entry")
		}
		page = invoke[api.PlaybackSessionPage](t, e, "listPlaybackSessions", map[string]any{"query": map[string]any{"target": "host"}})
		if len(page.Items) != 1 || page.Items[0].SessionId != id {
			t.Fatal("host filter includes receiver")
		}
		invoke[api.CommandReceipt](t, e, "commandPlayback", commandInput(t, e, id, "setVolume", "volume", map[string]any{"volume": 0.25}))
		s = invoke[map[string]any](t, e, "getPlaybackSession", pathInput(id, nil))
		runtime := stored[api.PlaybackRuntimeRecord](t, f, storage.PlaybackRuntime, id)
		if s["volume"] != float64(runtime.Volume) {
			t.Fatal("volume projection differs from core")
		}
	})
}

func TestP4K1RecommendationTracks(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			_, e, track := scannedLibrary(t, tr)
			recs := invoke[api.PlaylistRecommendationPage](t, e, "listPlaylistRecommendations", map[string]any{})
			if len(recs.Items) == 0 {
				t.Fatal("recommendations empty")
			}
			ref := recs.Items[0]
			input := pathInput(ref.Id, nil)
			input["query"] = map[string]any{"cursor": ref.TracksPageRef.Cursor, "snapshotRevision": ref.SelectionVersion, "limit": 1}
			p := invoke[api.TrackPage](t, e, "listPlaylistRecommendationTracks", input)
			if len(p.Items) != 1 || p.Items[0].Id != track.Id || p.Revision != ref.SelectionVersion {
				t.Fatalf("tracks=%+v", p)
			}
			original := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
			if !reflect.DeepEqual(p.Items, original.Items) {
				t.Fatal("recommendation track projection differs")
			}
			input["query"] = map[string]any{"snapshotRevision": "0"}
			requireCode(t, e.call(t, "listPlaylistRecommendationTracks", "stale-recommendation", jsonBytes(t, input)), "precondition_failed")
		})
	}
}

func TestP4K1QueueOrder(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f, e, track := scannedLibrary(t, tr)
		p := invoke[api.Playlist](t, e, "createPlaylist", map[string]any{"body": map[string]any{"title": "Collection"}})
		p = invoke[api.Playlist](t, e, "addPlaylistEntries", pathInput(p.Id, map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{track.Id, track.Id, track.Id}}}))
		invoke[api.CollectionPreferencePage](t, e, "setCollectionPreferences", map[string]any{"body": map[string]any{"collectionId": "playlist:" + p.Id, "expectedRevision": "0", "shuffle": "on"}})
		s := invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": "dev_contract"}})
		snapshot := invoke[api.QueueSnapshot](t, e, "replaceQueue", pathInput(s.SessionId, map[string]any{"expectedRevision": s.Revision, "source": map[string]any{"kind": "playlist", "id": p.Id, "revision": p.Revision}, "startTrackIndex": 1}))
		if !snapshot.Policy.Shuffle {
			t.Fatal("collection shuffle preference ignored")
		}
		storedQueue := stored[api.PlaybackQueueRecord](t, f, storage.PlaybackQueues, s.SessionId)
		original := queue(t, e, s.SessionId)
		if snapshot.CurrentEntryId == nil || *snapshot.CurrentEntryId != original[1].EntryId {
			t.Fatal("start index lost")
		}
		input := pathInput(s.SessionId, nil)
		input["query"] = map[string]any{"order": "play", "limit": 1}
		ids := []string{}
		for {
			page := invoke[map[string]any](t, e, "getQueue", input)
			for _, raw := range page["items"].([]any) {
				entry := raw.(map[string]any)
				if entry["playPosition"] != float64(len(ids)) {
					t.Fatalf("play position=%v", entry)
				}
				ids = append(ids, entry["entryId"].(string))
			}
			next, ok := page["nextCursor"].(string)
			if !ok {
				break
			}
			input["query"] = map[string]any{"order": "play", "limit": 1, "cursor": next}
		}
		if !reflect.DeepEqual(ids, storedQueue.PlayOrder) {
			t.Fatalf("play order=%v want %v", ids, storedQueue.PlayOrder)
		}
		positions := map[string]int{}
		for i, id := range ids {
			positions[id] = i
		}
		for _, entry := range original {
			if entry.PlayPosition != positions[entry.EntryId] {
				t.Fatal("original view lost play position")
			}
		}
		first := invoke[api.QueueEntryPage](t, e, "getQueue", map[string]any{"path": map[string]any{"id": s.SessionId}, "query": map[string]any{"order": "play", "limit": 1}})
		requireCode(t, e.call(t, "getQueue", "cross-order", jsonBytes(t, map[string]any{"path": map[string]any{"id": s.SessionId}, "query": map[string]any{"cursor": *first.NextCursor}})), "cursor_expired")
	})
}

func TestP4K1LocalPairingApproval(t *testing.T) {
	for _, tr := range []transport{ipc, bridge, wails} {
		t.Run(string(tr), func(t *testing.T) {
			f := newFixture(t, server.APIRuntimeOptions{Headless: true})
			local := newEndpoint(t, f, tr)
			receiver := newEndpoint(t, f, lan)
			start := func(device string) (api.PairingInvitation, api.PairingSession) {
				inv := invoke[api.PairingInvitation](t, local, "createPairingInvitation", map[string]any{"body": map[string]any{"mode": "code"}})
				s := invoke[api.PairingSession](t, receiver, "startPairingSession", map[string]any{"body": map[string]any{"invitationId": inv.InvitationId, "candidate": map[string]any{"deviceId": device, "displayName": "Receiver", "roles": []string{"receiver"}}, "nonce": device}})
				return inv, s
			}
			inv, s := start("dev_candidate")
			public := invoke[map[string]any](t, receiver, "getPairingSession", pathInput(s.SessionId, nil))
			if public["candidate"] != nil || public["invitationId"] != nil {
				t.Fatal("public session leaked local approval details")
			}
			requireCode(t, receiver.call(t, "listPairingSessions", "remote-pending", jsonBytes(t, map[string]any{})), "not_found")
			p := invoke[map[string]any](t, local, "listPairingSessions", map[string]any{})
			if len(p["items"].([]any)) != 1 {
				t.Fatal("pending session missing")
			}
			pending := p["items"].([]any)[0].(map[string]any)
			if pending["invitationId"] != inv.InvitationId || pending["candidate"].(map[string]any)["deviceId"] != "dev_candidate" {
				t.Fatal("candidate binding missing")
			}
			secret := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
			confirm := pathInput(s.SessionId, map[string]any{"sessionId": s.SessionId, "code": *inv.Code, "replacementToken": secret})
			requireCode(t, receiver.call(t, "confirmPairingSession", "before-approval", jsonBytes(t, confirm)), "resource_busy")
			approved := invoke[api.PairingSession](t, local, "approvePairingSession", pathInput(s.SessionId, nil))
			if approved.State != "approved" {
				t.Fatalf("state=%s", approved.State)
			}
			credential := invoke[api.DeviceCredential](t, receiver, "confirmPairingSession", confirm)
			if credential.DeviceId != "dev_candidate" {
				t.Fatal("approval changed candidate")
			}
			rejectedInvitation, rejected := start("dev_rejected")
			rejected = invoke[api.PairingSession](t, local, "rejectPairingSession", pathInput(rejected.SessionId, nil))
			if rejected.State != "cancelled" {
				t.Fatal("rejection lost")
			}
			state := invoke[api.PairingSession](t, local, "getPairingSession", pathInput(rejected.SessionId, nil))
			if state.State != rejected.State {
				t.Fatal("rejected session not retained")
			}
			requireCode(t, receiver.call(t, "confirmPairingSession", "after-rejection", jsonBytes(t, pathInput(rejected.SessionId, map[string]any{"sessionId": rejected.SessionId, "code": *rejectedInvitation.Code, "replacementToken": secret}))), "not_found")
			requireCode(t, local.call(t, "approvePairingSession", "approve-rejected", jsonBytes(t, pathInput(rejected.SessionId, nil))), "precondition_failed")
			p = invoke[map[string]any](t, local, "listPairingSessions", map[string]any{})
			if len(p["items"].([]any)) != 0 {
				t.Fatal("terminal sessions remain pending")
			}
		})
	}
}

func TestP4K1AnchorReport(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a"})
		g := attachFake(t, f, id, "engine_anchor", e)
		claim(t, e, id, "dev_contract", "engine_anchor")
		command(t, e, id, "play", "anchor-play")
		s := session(t, e, id)
		now := s.PositionAnchor.AnchoredAt
		g.report(t, api.EngineReport{Kind: "paused", EngineInstanceId: *s.EngineInstanceId, AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", PositionSeconds: ptr(9.5)})
		s = session(t, e, id)
		if s.PositionAnchor.Playing || s.PositionAnchor.PositionMs != 9500 || s.PositionAnchor.AnchoredAt.Before(now) {
			t.Fatalf("report anchor=%+v", s.PositionAnchor)
		}
	})
}
