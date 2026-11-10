package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
)

func cliRuntime(t *testing.T, options ...phase3adapters.Options) *APIRuntime {
	t.Helper()
	dir := t.TempDir()
	repo, err := repository.Open(dir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var p phase3adapters.Options
	if len(options) > 0 {
		p = options[0]
	}
	p.Repository = repo
	p.Network = cliNetworkProbe{}
	return runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: len(options) == 0, Phase3: p})
}

func cliValue[T any](t *testing.T, r *APIRuntime, op string, input any) T {
	t.Helper()
	return invokeRuntime(t, r, op, fmt.Sprintf("cli-test-%d", time.Now().UnixNano()), input).Body.(apicore.ResponseEnvelope).Result.(T)
}

func cliRun(t *testing.T, r cliTransport, input string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out bytes.Buffer
	err := runServiceCLI(ctx, r, args, strings.NewReader(input), &out)
	return out.String(), err
}

func cliTLS(t *testing.T, r *APIRuntime) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(r.LANHandler())
	var err error
	s.TLS, err = r.TLSConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func cliInvitation(t *testing.T, r *APIRuntime) api.PairingInvitation {
	t.Helper()
	return cliValue[api.PairingInvitation](t, r, "createPairingInvitation", api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "code"}})
}

func cliQRInvitation(t *testing.T, r *APIRuntime) api.PairingInvitation {
	t.Helper()
	return cliValue[api.PairingInvitation](t, r, "createPairingInvitation", api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
}

func TestServiceCLICodePairRequiresLocalApproval(t *testing.T) {
	a, b := cliRuntime(t), cliRuntime(t)
	type confirmation struct {
		status  int
		failure api.FailureResponse
	}
	observed := make(chan confirmation, 1)
	handler := b.LANHandler()
	remote := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/confirm") {
			handler.ServeHTTP(w, req)
			return
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		var failure api.FailureResponse
		_ = json.Unmarshal(recorder.Body.Bytes(), &failure)
		observed <- confirmation{recorder.Code, failure}
		for key, values := range recorder.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(recorder.Code)
		_, _ = w.Write(recorder.Body.Bytes())
	}))
	var err error
	remote.TLS, err = b.TLSConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	remote.StartTLS()
	defer remote.Close()
	inv := cliInvitation(t, b)
	out, err := cliRun(t, a, inv.SpkiFingerprint+"\n"+inv.InvitationId+"\n"+*inv.Code+"\n", "--sync-pair", remote.URL)
	if err == nil {
		t.Fatalf("unapproved code pairing succeeded: %s", out)
	}
	select {
	case result := <-observed:
		if result.status != http.StatusConflict || result.failure.Error.Code != "resource_busy" {
			t.Fatalf("unexpected confirmation failure: HTTP=%d API=%+v CLI=%v", result.status, result.failure.Error, err)
		}
		t.Logf("unapproved confirm: HTTP %d, API %s; pairPeer exposes %v", result.status, result.failure.Error.Code, err)
	default:
		t.Fatalf("pairing failed before confirmation: %v %s", err, out)
	}
	pending := cliValue[api.PairingSessionPage](t, b, "listPairingSessions", api.ListPairingSessionsRequest{})
	if len(pending.Items) != 1 || pending.Items[0].InvitationId == nil || *pending.Items[0].InvitationId != inv.InvitationId {
		t.Fatalf("missing pending candidate: %+v", pending)
	}
	for _, r := range []*APIRuntime{a, b} {
		if devices := cliValue[api.DevicePage](t, r, "listDevices", api.ListDevicesRequest{}); len(devices.Items) != 0 {
			t.Fatalf("unapproved candidate was authorised: %+v", devices.Items)
		}
	}
}

type cliScanner struct{ path string }

func (s cliScanner) Scan(context.Context, []string) ([]scanner.Song, error) {
	return []scanner.Song{{Path: s.path, Title: "CLI track", Artist: "CLI artist", Album: "CLI album", FileType: ".flac"}}, nil
}

type cliDialog struct{ root string }

func (d cliDialog) Select(context.Context, api.FileSelectionRequest) ([]string, error) {
	return []string{d.root}, nil
}

func TestServiceCLIPairAndAutoSyncPinnedTLS(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "track.flac")
	if err := os.WriteFile(path, []byte("catalogue fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	a := cliRuntime(t, phase3adapters.Options{Scanner: cliScanner{path}, FileDialog: cliDialog{dir}})
	b := cliRuntime(t)
	remote := cliTLS(t, b)
	inv := cliQRInvitation(t, b)
	out, err := cliRun(t, a, inv.SpkiFingerprint+"\n"+inv.InvitationId+"\n"+*inv.Secret+"\n", "--sync-pair", remote.URL)
	if err != nil {
		t.Fatalf("pair: %v\n%s", err, out)
	}
	aid := cliValue[api.Identity](t, a, "getIdentity", api.GetIdentityRequest{}).DeviceId
	bid := cliValue[api.Identity](t, b, "getIdentity", api.GetIdentityRequest{}).DeviceId
	for _, peer := range []struct {
		r  *APIRuntime
		id string
	}{{a, bid}, {b, aid}} {
		page := cliValue[api.DevicePage](t, peer.r, "listDevices", api.ListDevicesRequest{})
		found := false
		for _, d := range page.Items {
			if d.DeviceId == peer.id && d.RevokedAt == nil {
				found = true
			}
		}
		if !found {
			t.Fatalf("authorised peer %s missing: %+v", peer.id, page.Items)
		}
	}
	selected := cliValue[api.FileSelection](t, a, "selectLocalFiles", api.SelectLocalFilesRequest{Body: api.FileSelectionRequest{Kind: "folder", Purpose: "libraryRoot"}})
	roots := cliValue[api.LibraryRoots](t, a, "getLibraryRoots", api.GetLibraryRootsRequest{})
	roots = cliValue[api.LibraryRoots](t, a, "setLibraryRoots", api.SetLibraryRootsRequest{Body: api.LibraryRootsSet{ExpectedRevision: roots.Revision, GrantIds: []string{selected.Grants[0].GrantId}}})
	job := cliValue[api.Job](t, a, "scanLibrary", map[string]any{"body": map[string]any{"rootIds": []string{roots.Roots[0].RootId}}})
	var output bytes.Buffer
	if err := waitCLIJob(context.Background(), a, job, &output); err != nil {
		t.Fatalf("scan: %v %s", err, output.String())
	}
	source := cliValue[api.TrackPage](t, a, "listTracks", api.ListTracksRequest{}).Items[0]
	policy := cliValue[api.SyncPolicy](t, a, "getSyncPolicy", api.GetSyncPolicyRequest{})
	cliValue[api.SyncPolicy](t, a, "setSyncPolicy", api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: policy.Revision, PeerIds: []string{bid}, Direction: "both", CatalogueOnly: true, Encoding: policy.Encoding}})
	out, err = cliRun(t, a, "", "--sync-auto-once")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	replica := cliValue[api.Track](t, b, "getTrack", api.GetTrackRequest{Path: api.GetTrackPath{Id: source.Id}})
	if replica.Id != source.Id || replica.Title != source.Title {
		t.Fatalf("catalogue differs: source=%+v replica=%+v", source, replica)
	}
	for _, verb := range []string{"--sync-pull", "--sync-pull-one"} {
		out, err := cliRun(t, a, "", verb, remote.URL)
		if err != nil || !strings.Contains(out, bid+" pull:") || strings.Contains(out, bid+" push:") {
			t.Fatalf("%s: %v\n%s", verb, err, out)
		}
		if verb == "--sync-pull-one" && !strings.Contains(out, "Deprecated:") {
			t.Fatalf("missing limit deprecation: %s", out)
		}
	}
	policy = cliValue[api.SyncPolicy](t, a, "getSyncPolicy", api.GetSyncPolicyRequest{})
	cliValue[api.SyncPolicy](t, a, "setSyncPolicy", api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: policy.Revision, PeerIds: []string{}, Direction: "push", CatalogueOnly: true, Encoding: policy.Encoding}})
	out, err = cliRun(t, a, "", "--sync-auto-once")
	if err != nil || !strings.Contains(out, bid+" push:") || strings.Contains(out, bid+" pull:") {
		t.Fatalf("manual auto-sync must use the policy direction for every authorised peer, even when scheduling is disabled: %s %v", out, err)
	}
	policy = cliValue[api.SyncPolicy](t, a, "getSyncPolicy", api.GetSyncPolicyRequest{})
	cliValue[api.SyncPolicy](t, a, "setSyncPolicy", api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: policy.Revision, PeerIds: []string{}, Direction: "pull", CatalogueOnly: true, Encoding: policy.Encoding}})
	remote.Close()
	out, err = cliRun(t, a, "", "--sync-auto-once")
	if err == nil || !strings.Contains(out, "partiallySucceeded") || !strings.Contains(out, "peerUnreachable") {
		t.Fatalf("unreachable peer must fail with its resumable result: %s %v", out, err)
	}
}

func TestServiceCLIPinMismatchDoesNotAuthorise(t *testing.T) {
	a, b := cliRuntime(t), cliRuntime(t)
	remote := cliTLS(t, b)
	inv := cliQRInvitation(t, b)
	otherPin := cliValue[api.NetworkStatus](t, a, "getNetworkStatus", api.GetNetworkStatusRequest{}).SpkiFingerprint
	out, err := cliRun(t, a, *otherPin+"\n"+inv.InvitationId+"\n"+*inv.Secret+"\n", "--sync-pair", remote.URL)
	if err == nil {
		t.Fatalf("untrusted pin was accepted: %s", out)
	}
	for _, r := range []*APIRuntime{a, b} {
		devices := cliValue[api.DevicePage](t, r, "listDevices", api.ListDevicesRequest{})
		if len(devices.Items) != 0 {
			t.Fatalf("mismatched pin authorised devices: %+v", devices.Items)
		}
	}
	if strings.Contains(out, *inv.Secret) {
		t.Fatal("pairing secret leaked to output")
	}
}

func TestServiceCLIEmptyAndUnpaired(t *testing.T) {
	r := cliRuntime(t)
	if out, err := cliRun(t, r, "", "--sync-auto-once"); err != nil || !strings.Contains(out, "No authorised sync peers") {
		t.Fatalf("empty peers: %s %v", out, err)
	}
	if out, err := cliRun(t, r, "", "--sync-pull", "https://127.0.0.1:443"); err == nil {
		t.Fatalf("unpaired pull succeeded: %s", out)
	}
	for _, args := range [][]string{{"--sync-pair"}, {"--sync-pair", "http://127.0.0.1"}, {"--sync-pair", "https://user@127.0.0.1"}, {"--sync-pull-one"}, {"--pairing-reject"}, {"--pairing-approve"}, {"--pairing-approve", "id", "extra"}, {"--pairing-reject", "id", "extra"}} {
		if _, err := cliRun(t, r, "", args...); err == nil {
			t.Fatalf("missing argument error: %v", args)
		}
	}
}

func TestServiceCLIPairingDecisions(t *testing.T) {
	for _, verb := range []string{"--pairing-approve", "--pairing-reject"} {
		t.Run(verb, func(t *testing.T) {
			r := cliRuntime(t)
			inv := cliInvitation(t, r)
			session := cliValue[api.PairingSession](t, r, "startPairingSession", api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(inv.InvitationId), Candidate: api.DeviceCandidate{DeviceId: "dev_cli_decision", DisplayName: "CLI decision", Roles: []api.DeviceCandidateRoles{"host"}}, Nonce: "cli-decision"}})
			out, err := cliRun(t, r, "", verb, session.SessionId)
			decided := cliValue[api.PairingSession](t, r, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
			if err != nil || decided.State == session.State || !strings.Contains(out, session.SessionId) || !strings.Contains(out, string(decided.State)) {
				t.Fatalf("decision did not reach session: before=%+v after=%+v output=%s err=%v", session, decided, out, err)
			}
		})
	}
}

func TestServiceCLIPairingSessions(t *testing.T) {
	r := cliRuntime(t)
	inv := cliInvitation(t, r)
	start := api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(inv.InvitationId), Candidate: api.DeviceCandidate{DeviceId: "dev_cli_candidate", DisplayName: "CLI candidate", Roles: []api.DeviceCandidateRoles{"host"}}, Nonce: "cli-nonce"}}
	session := cliValue[api.PairingSession](t, r, "startPairingSession", start)
	out, err := cliRun(t, r, "", "--pairing-list")
	if err != nil || !strings.Contains(out, inv.InvitationId) || !strings.Contains(out, session.SessionId) || !strings.Contains(out, start.Body.Candidate.DisplayName) || !strings.Contains(out, start.Body.Candidate.DeviceId) {
		t.Fatalf("pending list: %s %v", out, err)
	}
	out, err = cliRun(t, r, "", "--pairing-approve", session.SessionId)
	approved := cliValue[api.PairingSession](t, r, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
	if err != nil || approved.State == session.State || !strings.Contains(out, string(approved.State)) {
		t.Fatalf("approval did not reach session: %+v %s %v", approved, out, err)
	}
	if out, err := cliRun(t, r, "", "--pairing-list"); err != nil || strings.Contains(out, session.SessionId) {
		t.Fatalf("approved session remained pending: %s %v", out, err)
	}
	if out, err := cliRun(t, r, "", "--pairing-list", session.SessionId); err != nil || !strings.Contains(out, session.SessionId) || !strings.Contains(out, string(approved.State)) {
		t.Fatalf("explicit session lookup: %s %v", out, err)
	}
	replacement := make([]byte, 32)
	if _, err := rand.Read(replacement); err != nil {
		t.Fatal(err)
	}
	credential := cliValue[api.DeviceCredential](t, r, "confirmPairingSession", api.ConfirmPairingSessionRequest{Path: api.ConfirmPairingSessionPath{Id: session.SessionId}, Body: api.PairingConfirm{SessionId: session.SessionId, Code: *inv.Code, ReplacementToken: base64.RawURLEncoding.EncodeToString(replacement)}})
	if credential.DeviceId != start.Body.Candidate.DeviceId {
		t.Fatalf("approved candidate differs: %+v", credential)
	}

	inv = cliInvitation(t, r)
	start.Body.InvitationId = invitationRef(inv.InvitationId)
	session = cliValue[api.PairingSession](t, r, "startPairingSession", start)
	out, err = cliRun(t, r, "", "--pairing-reject", session.SessionId)
	rejected := cliValue[api.PairingSession](t, r, "getPairingSession", api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
	unchanged := cliValue[api.PairingInvitation](t, r, "getPairingInvitation", api.GetPairingInvitationRequest{Path: api.GetPairingInvitationPath{Id: inv.InvitationId}})
	if err != nil || rejected.State == session.State || !strings.Contains(out, string(rejected.State)) || unchanged.State != inv.State || unchanged.Revision != inv.Revision {
		t.Fatalf("session rejection changed invitation: session=%+v invitation=%+v output=%s err=%v", rejected, unchanged, out, err)
	}
	if out, err := cliRun(t, r, "", "--pairing-list"); err != nil || strings.Contains(out, session.SessionId) {
		t.Fatalf("rejected session remained pending: %s %v", out, err)
	}
	if _, err := cliRun(t, r, "", "--pairing-approve", session.SessionId); err == nil {
		t.Fatal("rejected session was approved")
	}
	if _, err := cliRun(t, r, "", "--pairing-reject", inv.InvitationId); err == nil {
		t.Fatal("invitation ID was accepted as a session ID")
	}
}

func TestServiceCLIStartupHasNoLegacyLoop(t *testing.T) {
	for _, path := range []string{"app.go", "app_serve.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if method, ok := call.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "startSyncAutoLoop" {
					t.Errorf("%s starts the legacy loop", path)
				}
			}
			return true
		})
	}
	var syncTicker *cliTicker
	r := cliRuntime(t, phase3adapters.Options{NewTicker: func(interval time.Duration) phase3adapters.Ticker {
		ticker := &cliTicker{ticks: make(chan time.Time)}
		if interval == 15*time.Minute {
			syncTicker = ticker
		}
		return ticker
	}})
	if syncTicker == nil {
		t.Fatal("runtime did not schedule the service auto-sync loop")
	}
	r.Close()
	if !syncTicker.stopped.Load() {
		t.Fatal("runtime did not stop the sync schedule")
	}
}

type cliTicker struct {
	ticks   chan time.Time
	stopped atomic.Bool
}

func (t *cliTicker) C() <-chan time.Time { return t.ticks }
func (t *cliTicker) Stop()               { t.stopped.Store(true) }

func invitationRef(id api.InvitationId) *api.InvitationId { return &id }
