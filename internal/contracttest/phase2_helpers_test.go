package contracttest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/server"
)

var phase2Requests atomic.Uint64

func ptr[T any](v T) *T { return &v }
func invoke[T any](t *testing.T, e *endpoint, id string, input any) T {
	t.Helper()
	r := e.call(t, id, fmt.Sprintf("p2_%d", phase2Requests.Add(1)), jsonBytes(t, input))
	requireCode(t, r, "")
	var v T
	if err := json.Unmarshal(resultDTO(t, r.Result), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func pathInput(id string, body any) map[string]any {
	v := map[string]any{"path": map[string]string{"id": id}}
	if body != nil {
		v["body"] = body
	}
	return v
}
func session(t *testing.T, e *endpoint, id string) api.PlaybackSession {
	return invoke[api.PlaybackSession](t, e, "getPlaybackSession", pathInput(id, nil))
}
func commandInput(t *testing.T, e *endpoint, id, kind, key string, extra map[string]any) map[string]any {
	t.Helper()
	b := map[string]any{"kind": kind, "idempotencyKey": key, "expectedRevision": session(t, e, id).Revision}
	for k, v := range extra {
		b[k] = v
	}
	return pathInput(id, b)
}
func command(t *testing.T, e *endpoint, id, kind, key string) api.CommandReceipt {
	t.Helper()
	var out api.CommandReceipt
	waitFor(t, func() bool {
		r := e.call(t, "commandPlayback", fmt.Sprintf("command_%d", phase2Requests.Add(1)), jsonBytes(t, commandInput(t, e, id, kind, key, nil)))
		if revisionRace(r) {
			return false
		}
		requireCode(t, r, "")
		if err := json.Unmarshal(resultDTO(t, r.Result), &out); err != nil {
			t.Fatal(err)
		}
		return true
	})
	return out
}
func claim(t *testing.T, e *endpoint, id, target, engine string) api.PlaybackSession {
	t.Helper()
	var out api.PlaybackSession
	waitFor(t, func() bool {
		s := session(t, e, id)
		r := e.call(t, "claimPlaybackTarget", fmt.Sprintf("claim_%d", phase2Requests.Add(1)), jsonBytes(t, pathInput(id, api.TargetClaim{TargetDeviceId: target, EngineInstanceId: engine, ExpectedRevision: s.Revision, ExpectedAuthorityEpoch: s.AuthorityEpoch})))
		if revisionRace(r) {
			return false
		}
		requireCode(t, r, "")
		if err := json.Unmarshal(resultDTO(t, r.Result), &out); err != nil {
			t.Fatal(err)
		}
		return true
	})
	return out
}

func put(t *testing.T, f *fixture, changes ...repository.EntityChange) {
	t.Helper()
	if _, err := f.repo.Commit(context.Background(), repository.CommitRequest{Entities: changes}); err != nil {
		t.Fatal(err)
	}
}
func entity(t *testing.T, col, id string, v any) repository.EntityChange {
	return repository.EntityChange{Collection: col, ID: id, Value: jsonBytes(t, v)}
}
func stored[T any](t *testing.T, f *fixture, col, id string) T {
	t.Helper()
	s, err := f.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	raw, ok := s.Get(col, id)
	if !ok {
		t.Fatalf("missing %s/%s", col, id)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("state did not converge")
		}
		runtime.Gosched()
	}
}

// The library port exposes repository-seeded tracks. The runtime has no product
// library adapter yet; all playback, media and offline services remain real.
type phase2Library struct {
	application.LibraryService
	repo repository.Repository
}

func (l *phase2Library) TrackInventory(_ context.Context, _ application.Caller, _ api.TrackId, locator *api.FileLocator) (application.TrackInventory, error) {
	return application.TrackInventory{LocalAudio: locator != nil}, nil
}
func (l *phase2Library) ListTracks(ctx context.Context, _ application.Caller, _ api.ListTracksRequest) (api.TrackPage, error) {
	s, err := l.repo.Snapshot(ctx)
	if err != nil {
		return api.TrackPage{}, err
	}
	defer s.Close()
	items, _ := s.List(storage.Tracks, repository.ListOptions{Limit: 200})
	p := api.TrackPage{Items: []api.Track{}, Revision: s.Revision(), EventWatermark: "0", SnapshotCursor: "fixture_tracks"}
	for _, item := range items {
		var track api.Track
		if err := json.Unmarshal(item.Value, &track); err != nil {
			return p, err
		}
		p.Items = append(p.Items, track)
	}
	return p, s.Err()
}

// Token selection is immutable and shared by the LAN control and engine clients.
type phase2Verifier struct{}

func (phase2Verifier) Verify(_ context.Context, token string) (apicore.Principal, error) {
	p := devicePrincipal()
	p.CredentialGeneration = "1"
	switch token {
	case "observer":
		p.DeviceID = "dev_observer"
	case "blind":
		p.DeviceID = "dev_blind"
		delete(p.Scopes, "playback.read")
		delete(p.Scopes, "receiver.report")
	}
	return p, nil
}
func phase2Fixture(t *testing.T, o server.APIRuntimeOptions) *fixture {
	l := &phase2Library{}
	o.Ports.Library = l
	o.Verifier = phase2Verifier{}
	f := newFixture(t, o)
	l.repo = f.repo
	// Seed credentials for the paired device principals used by LAN clients.
	raw, err := os.ReadFile("../../api/fixtures/track-extra.json")
	if err != nil {
		t.Fatal(err)
	}
	changes := []repository.EntityChange{}
	for i, id := range []string{"track_a", "track_b", "track_c"} {
		var track api.Track
		if err := json.Unmarshal(raw, &track); err != nil {
			t.Fatal(err)
		}
		track.Id = id
		track.Statistics = api.TrackStatistics{PlayCount: "0"}
		path := filepath.Join(t.TempDir(), id+".flac")
		data := []byte(fmt.Sprintf("phase two media %d", i))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		changes = append(changes, entity(t, storage.Tracks, id, track), entity(t, storage.FileLocators, id, api.FileLocator{Path: path}))
	}
	scopes := []api.FeatureScope{}
	for scope := range devicePrincipal().Scopes {
		scopes = append(scopes, api.FeatureScope(scope))
	}
	slices.Sort(scopes)
	for _, id := range []string{"dev_contract", "dev_observer", "dev_blind"} {
		changes = append(changes, entity(t, storage.Devices, id, api.Device{DeviceId: id, Scopes: scopes, Roles: []api.DeviceRoles{"receiver"}, ReportRelayDeviceIds: []string{}, CredentialExpiresAt: fixedTime.Add(24 * time.Hour), Revision: "1", DisplayName: id}), entity(t, storage.Credentials, id, api.CredentialRecord{DeviceId: id, Scopes: scopes, CreatedAt: fixedTime, ExpiresAt: fixedTime.Add(24 * time.Hour), CredentialGeneration: "1", SecretRef: "test", TokenHash: strings.Repeat("a", 64)}))
	}
	put(t, f, changes...)
	return f
}
func newSession(t *testing.T, e *endpoint, target string, tracks []string) string {
	t.Helper()
	s := invoke[api.PlaybackSession](t, e, "createPlaybackSession", map[string]any{"body": api.PlaybackSessionCreate{TargetDeviceId: target}})
	replace(t, e, s.SessionId, tracks)
	return s.SessionId
}
func replace(t *testing.T, e *endpoint, id string, tracks []string) api.QueueSnapshot {
	t.Helper()
	var q api.QueueSnapshot
	waitFor(t, func() bool {
		r := e.call(t, "replaceQueue", fmt.Sprintf("replace_%d", phase2Requests.Add(1)), jsonBytes(t, pathInput(id, map[string]any{"expectedRevision": session(t, e, id).Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": tracks}})))
		if revisionRace(r) {
			return false
		}
		requireCode(t, r, "")
		if err := json.Unmarshal(resultDTO(t, r.Result), &q); err != nil {
			t.Fatal(err)
		}
		return true
	})
	return q
}
func revisionRace(r response) bool {
	if r.code() != "precondition_failed" {
		return false
	}
	d, _ := r.Error["details"].(map[string]any)
	return d["reason"] == "revision_mismatch"
}

func queue(t *testing.T, e *endpoint, id string) []api.QueueEntry {
	return invoke[api.QueueEntryPage](t, e, "getQueue", pathInput(id, nil)).Items
}
func current(t *testing.T, f *fixture, id string) string {
	t.Helper()
	r := stored[api.PlaybackQueueRecord](t, f, storage.PlaybackQueues, id)
	if r.CurrentEntryId == nil {
		return ""
	}
	return *r.CurrentEntryId
}
func history(t *testing.T, e *endpoint) []api.PlayHistoryEntry {
	return invoke[api.PlayHistoryPage](t, e, "listPlayHistory", map[string]any{}).Items
}

// Local transports authenticate the OS user. A paired iPhone always connects
// over LAN; each scenario's controlling API still traverses its named transport.
type fakeRemoteEngine struct {
	endpoint          *endpoint
	stream            *endpoint
	disconnect        func()
	session, instance string
	attachment        api.EngineAttachment
	sequence          uint64
	now               time.Time
	prepared          map[string]api.PrepareDirectiveAction
	entry             string
	occurrence        int
	position          float64
	seen              map[string]bool
	events            map[string]bool
}

func attachFake(t *testing.T, f *fixture, id, instance string, stream *endpoint) *fakeRemoteEngine {
	t.Helper()
	e := newEndpoint(t, f, lan)
	a := invoke[api.EngineAttachment](t, e, "attachPlaybackEngine", map[string]any{"body": api.EngineAttach{TargetDeviceId: "dev_contract", EngineInstanceId: instance, BootEpoch: "boot_phone", Profile: api.EngineProfile{Kind: "iPhone", AcceptedProfiles: []string{"original"}, SupportedActions: []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing", "activateOfflinePlan"}}, SupportedActions: []string{"prepare", "play", "pause", "stop", "seek", "setVolume", "setProcessing", "activateOfflinePlan"}}})
	stream.engineInstance = instance
	disconnect := stream.subscribe(t, []string{"engine", "playback", "queue", "library"})
	return &fakeRemoteEngine{endpoint: e, stream: stream, disconnect: disconnect, session: id, instance: instance, attachment: a, now: fixedTime, prepared: map[string]api.PrepareDirectiveAction{}, seen: map[string]bool{}, events: map[string]bool{}}
}
func (g *fakeRemoteEngine) report(t *testing.T, reports ...api.EngineReport) api.ReportAck {
	t.Helper()
	return invoke[api.ReportAck](t, g.endpoint, "reportPlaybackEngine", pathInput(g.session, api.OnlineEngineReportBatch{Kind: "online", Reports: reports}))
}
func (g *fakeRemoteEngine) observation(t *testing.T, kind api.EngineReportKind) api.ReportAck {
	t.Helper()
	g.sequence++
	s := session(t, g.endpoint, g.session)
	report := api.EngineReport{Kind: kind, EngineInstanceId: g.instance, AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: fmt.Sprint(g.sequence), PositionSeconds: ptr(g.position)}
	if kind == "ended" {
		entries := queue(t, g.endpoint, g.session)
		for _, entry := range entries {
			if entry.EntryId == g.entry {
				report.Observation = &api.PlayObservation{ObservationId: fmt.Sprintf("obs_%s_%d", g.instance, g.sequence), OriginDeviceId: "dev_contract", DeviceSequence: report.DeviceSequence, PlaybackSessionId: &g.session, ExecutionEpoch: &s.AuthorityEpoch, EntryId: &g.entry, EntryOccurrence: &g.occurrence, TrackId: entry.TrackId, OccurredAt: g.now, ElapsedMilliseconds: int(g.position * 1000), FinishReason: "ended"}
				break
			}
		}
		if report.Observation == nil {
			t.Fatal("ended without active entry")
		}
	}
	return g.report(t, report)
}
func (g *fakeRemoteEngine) tick(t *testing.T, d time.Duration) {
	g.now = g.now.Add(d)
	g.position += d.Seconds()
	g.observation(t, "position")
}
func (g *fakeRemoteEngine) pending(t *testing.T) []api.PlaybackDirective {
	t.Helper()
	s := session(t, g.endpoint, g.session)
	if s.PendingDirectives == nil {
		return nil
	}
	return *s.PendingDirectives
}
func (g *fakeRemoteEngine) frame(t *testing.T, deadline time.Time) api.EventEnvelope {
	t.Helper()
	select {
	case raw := <-g.stream.frames:
		validateHTTPResponse(t, "subscribeEvents", 200, raw)
		var e api.EventEnvelope
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatal(err)
		}
		g.events[e.Kind] = true
		return e
	case <-time.After(time.Until(deadline)):
		t.Fatal("engine event timed out")
	}
	return api.EventEnvelope{}
}
func (g *fakeRemoteEngine) awaitDirectives(t *testing.T, pending []api.PlaybackDirective) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	wanted := map[string]bool{}
	for _, d := range pending {
		wanted[d.DirectiveId] = true
	}
	received := map[string]api.PlaybackDirective{}
	for len(received) < len(wanted) {
		if time.Now().After(deadline) {
			t.Fatal("pending directive delivery timed out")
		}
		e := g.frame(t, deadline)
		if e.Kind != "engine.directive" {
			continue
		}
		d, err := e.Payload.AsPlaybackDirective()
		if err != nil {
			t.Fatal(err)
		}
		if wanted[d.DirectiveId] {
			received[d.DirectiveId] = d
		}
	}
}
func (g *fakeRemoteEngine) applyPending(t *testing.T) {
	t.Helper()
	pending := g.pending(t)
	g.awaitDirectives(t, pending)
	slices.SortFunc(pending, func(a, b api.PlaybackDirective) int {
		x, _ := strconv.ParseUint(a.DirectiveSequence, 10, 64)
		y, _ := strconv.ParseUint(b.DirectiveSequence, 10, 64)
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	for _, d := range pending {
		if !g.seen[d.DirectiveId] {
			kind, _ := d.Action.Discriminator()
			switch kind {
			case "prepare":
				a, err := d.Action.AsPrepareDirectiveAction()
				if err != nil {
					t.Fatal(err)
				}
				g.prepared[d.DirectiveSequence] = a
			case "play":
				if d.DependsOnSequence == nil {
					t.Fatal("play has no prepare")
				}
				a, ok := g.prepared[*d.DependsOnSequence]
				if !ok {
					t.Fatal("missing prepare")
				}
				g.entry = a.EntryId
				g.position = 0
				if a.EntryOccurrence != nil {
					g.occurrence = *a.EntryOccurrence
				}
			case "seek":
				a, _ := d.Action.AsSeekDirectiveAction()
				g.position = a.PositionSeconds
			case "stop":
				g.position = 0
			case "pause", "setVolume", "setProcessing", "activateOfflinePlan":
			default:
				t.Fatalf("unsupported fake action %s", kind)
			}
			g.seen[d.DirectiveId] = true
		}
		g.sequence++
		ack := g.report(t, api.EngineReport{Kind: "directiveAck", EngineInstanceId: g.instance, AuthorityEpoch: d.AuthorityEpoch, DeviceSequence: fmt.Sprint(g.sequence), DirectiveAck: &api.DirectiveAck{DirectiveId: d.DirectiveId, DirectiveSequence: d.DirectiveSequence, Outcome: "applied"}})
		if ack.ReportReceipts == nil || len(*ack.ReportReceipts) != 1 || (*ack.ReportReceipts)[0].Status != "applied" {
			t.Fatalf("ack=%+v", ack)
		}
	}
}
func (g *fakeRemoteEngine) reconnect(t *testing.T) {
	t.Helper()
	g.disconnect()
	g.disconnect = g.stream.subscribe(t, []string{"engine", "playback", "queue", "library"})
}

func checkMedia(t *testing.T, e *endpoint) {
	t.Helper()
	resolution := invoke[api.MediaResolution](t, e, "resolveMedia", map[string]any{"body": map[string]any{"resource": map[string]any{"kind": "track", "trackId": "track_a"}, "acceptedProfiles": []string{"original"}, "purpose": "download"}})
	ready, err := resolution.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		t.Fatalf("resolution=%+v %v", ready, err)
	}
	// All runtimes serve bytes via LAN; IPC also serves the same byte endpoint.
	base := e.base
	client := e.client
	if client == nil {
		// Native transports resolve metadata; byte transfers use a fresh device
		// lease over LAN, rather than reusing an OS-local host lease.
		checkMedia(t, newEndpoint(t, e.f, lan))
		return
	}
	req, err := http.NewRequest("GET", base+ready.Lease.Url, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	req = req.WithContext(ctx)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		validateHTTPResponse(t, "readMedia", res.StatusCode, raw)
		t.Fatalf("bytes %d %s", res.StatusCode, raw)
	}
	if err := httpResponseSchema(t, "readMedia", 200, "application/octet-stream").VisitJSON(string(raw)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != ready.Sha256 || fmt.Sprint(len(raw)) != ready.ByteSize {
		t.Fatal("media digest/size mismatch")
	}
}

type fakeHost struct {
	mu     sync.Mutex
	state  audio.PlaybackSnapshot
	plays  int
	finish func()
}

func (p *fakeHost) Play(_ string, _ float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.plays++
	p.state = audio.PlaybackSnapshot{Playing: true, Duration: 180}
	return nil
}
func (p *fakeHost) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Playing = false
	p.state.Paused = true
	return nil
}
func (p *fakeHost) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Playing = true
	p.state.Paused = false
	return nil
}
func (p *fakeHost) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Playing = false
	p.state.Paused = false
	return nil
}
func (p *fakeHost) Seek(v float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Position = v
	return nil
}
func (p *fakeHost) SetVolume(float64)            {}
func (p *fakeHost) SetNormalisationGain(float64) {}
func (p *fakeHost) SetOnFinished(f func())       { p.mu.Lock(); defer p.mu.Unlock(); p.finish = f }
func (p *fakeHost) Snapshot() audio.PlaybackSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}
func (p *fakeHost) playCount() int { p.mu.Lock(); defer p.mu.Unlock(); return p.plays }
