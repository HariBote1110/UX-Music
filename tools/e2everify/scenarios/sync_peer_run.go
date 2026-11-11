package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/runner"
)

func init() { register(Scenario{Name: "85-sync-peer-run", Run: runSyncPeerRunScenario}) }

// runSyncPeerRunScenario runs two real product processes. Instance A is the one under test, with the
// synthetic fixture. Instance B starts on an empty data folder. B pairs with A by a QR invitation over
// pinned TLS on loopback (address 127.0.0.1:<A's LAN port>), then pulls from A and must end up with
// A's tracks. Both processes run loopback-only (UXM_LAN_LOOPBACK_ONLY=1): no mDNS, no non-loopback bind.
// It is not ReadOnly, so copy mode never runs it and no real data is pushed between instances.
func runSyncPeerRunScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	if s.binary == "" {
		c.expect("sync.peer-pair-success", false, "", "the product binary is not known to the session")
		return c.out
	}
	peer, err := startPeerInstance(ctx, s)
	if err != nil {
		c.expect("sync.peer-pair-success", false, "", "instance B did not start: "+err.Error())
		return c.out
	}
	defer peer.close()

	bID := str(resultOf(s.CallVia(ctx, peer.inv, "getIdentity", invoke.Input{})), "deviceId")
	aID := str(resultOf(s.Call(ctx, "getIdentity", invoke.Input{})), "deviceId")
	addr, addrErr := lanAddr(s)
	if bID == "" || aID == "" || addrErr != nil {
		c.expect("sync.peer-pair-success", false, "", fmt.Sprintf("identities or the LAN address are missing (B %q, A %q, %v)", bID, aID, addrErr))
		return c.out
	}
	pairWrongPin(ctx, s, &c, peer, addr, aID)
	pairSuccess(ctx, s, &c, peer, addr, aID)
	pullTwice(ctx, s, &c, peer, aID)
	return c.out
}

// peerInstance is the second product process: its IPC invoker, and the folder that holds its data and log.
type peerInstance struct {
	proc *runner.Process
	inv  *invoke.Invoker
	dir  string
}

// startPeerInstance starts instance B on a new empty data folder under /tmp, with a loopback-only LAN.
func startPeerInstance(ctx context.Context, s *Session) (*peerInstance, error) {
	dir, err := os.MkdirTemp("/tmp", "uxb-")
	if err != nil {
		return nil, err
	}
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	proc, err := runner.Start(ctx, runner.Config{Binary: s.binary, DataDir: dataDir, LogPath: filepath.Join(dir, "process.log")})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	inv, err := invoke.New(runner.SocketPath(dataDir))
	if err != nil {
		_ = proc.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &peerInstance{proc: proc, inv: inv, dir: dir}, nil
}

// close stops instance B and removes its folder. It runs on every path, including failures.
func (p *peerInstance) close() {
	_ = p.proc.Close()
	_ = os.RemoveAll(p.dir)
}

// jobErrorText renders the error object of a finished job, or "none" when the job carries none.
func jobErrorText(job map[string]any) string {
	raw, ok := job["error"]
	if !ok || raw == nil {
		return "none"
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return fmt.Sprintf("%v", raw)
	}
	return string(b)
}

// pairWrongPin pairs B with a fresh invitation whose SPKI pin is not A's. The job must end failed and
// B must not list A. The invitation is cancelled afterwards, so the success case has its own invitation.
func pairWrongPin(ctx context.Context, s *Session, c *checks, peer *peerInstance, addr, aID string) {
	id, secret, pin, err := newInvitation(ctx, s)
	if err != nil {
		c.expect("sync.peer-pair-wrong-pin", false, "", err.Error())
		return
	}
	defer cancelOpenInvitation(ctx, s, id)
	job, perr := pairPeerVia(ctx, s, peer.inv, addr, id, secret, flipFirstChar(pin))
	_, listed, lerr := listedDeviceRoles(ctx, s, peer.inv, aID)
	ok := perr == nil && str(job, "status") == "failed" && lerr == nil && !listed
	c.expect("sync.peer-pair-wrong-pin", ok,
		"pairPeer with a wrong pin ends failed and adds no device on B",
		fmt.Sprintf("pairPeer with a wrong pin: job error %v, job error object %s, status %q, A listed on B %v, listDevices error %v", perr, jobErrorText(job), str(job, "status"), listed, lerr))
}

// pairSuccess pairs B with a fresh invitation and the correct pin. The job must succeed with A's device
// id, and B must list A with the syncPeer role.
func pairSuccess(ctx context.Context, s *Session, c *checks, peer *peerInstance, addr, aID string) {
	id, secret, pin, err := newInvitation(ctx, s)
	if err != nil {
		c.expect("sync.peer-pair-success", false, "", err.Error())
		return
	}
	job, perr := pairPeerVia(ctx, s, peer.inv, addr, id, secret, pin)
	gotID := str(mapField(job, "result"), "deviceId")
	roles, listed, lerr := listedDeviceRoles(ctx, s, peer.inv, aID)
	ok := perr == nil && str(job, "status") == "succeeded" && gotID == aID && lerr == nil && listed && hasString(roles, "syncPeer")
	c.expect("sync.peer-pair-success", ok,
		"pairPeer on B succeeds with A's device id, and B lists A with role syncPeer",
		fmt.Sprintf("pairPeer on B: job error %v, job error object %s, status %q, result deviceId %q (want %q), A listed %v, roles %v, listDevices error %v", perr, jobErrorText(job), str(job, "status"), gotID, aID, listed, roles, lerr))
}

// pullTwice runs runSync pull on B from A twice. The first pull must import A's tracks into the empty B.
// The second identical pull must import nothing and must not duplicate a track.
func pullTwice(ctx context.Context, s *Session, c *checks, peer *peerInstance, aID string) {
	aLib, aerr := libraryVia(ctx, s, s.inv)
	before, berr := libraryVia(ctx, s, peer.inv)
	job1, imported1, err1 := runPullVia(ctx, s, peer.inv, aID)
	after1, aerr1 := libraryVia(ctx, s, peer.inv)
	missing := missingTitles(aLib.titles, after1.titles)
	// A completed pull has no pause: neither the job result nor any transfer item may carry a pauseReason.
	pauses, perr := pauseReasonsVia(ctx, s, peer.inv, str(job1, "jobId"))
	jobPause := str(mapField(job1, "result"), "pauseReason")
	// imported counts applied entities (tracks, albums, playlists, tombstones), so it is at least the track count.
	pullOK := aerr == nil && berr == nil && aerr1 == nil && err1 == nil && perr == nil && before.count == 0 &&
		str(job1, "status") == "succeeded" && imported1 > 0 && len(aLib.titles) > 0 &&
		after1.count == aLib.count && len(missing) == 0 && jobPause == "" && len(pauses) == 0 && imported1 >= after1.count
	c.expect("sync.peer-run-pull", pullOK,
		fmt.Sprintf("runSync pull on B from A imports %d entities; B holds %d tracks (A holds %d), every A title is present, and no pauseReason is set", imported1, after1.count, aLib.count),
		fmt.Sprintf("runSync pull: A library error %v, B before error %v (B held %d), job error %v, job error object %s, status %q, imported %d, job pauseReason %q, item pauseReasons %v (error %v), B after %d tracks (A holds %d), missing titles %v, after-pull error %v",
			aerr, berr, before.count, err1, jobErrorText(job1), str(job1, "status"), imported1, jobPause, pauses, perr, after1.count, aLib.count, missing, aerr1))

	job2, imported2, err2 := runPullVia(ctx, s, peer.inv, aID)
	after2, aerr2 := libraryVia(ctx, s, peer.inv)
	repeatOK := err2 == nil && aerr2 == nil && str(job2, "status") == "succeeded" &&
		imported2 == 0 && after2.count == after1.count && len(uniqueStrings(after2.titles)) == len(after2.titles)
	c.expect("sync.peer-run-repeat", repeatOK,
		fmt.Sprintf("a second identical pull imports 0 and B still holds %d tracks, none duplicated", after2.count),
		fmt.Sprintf("second pull: job error %v, job error object %s, status %q, imported %d, B tracks %d -> %d, distinct titles %d of %d, after error %v",
			err2, jobErrorText(job2), str(job2, "status"), imported2, after1.count, after2.count, len(uniqueStrings(after2.titles)), len(after2.titles), aerr2))
}

// newInvitation creates a QR invitation on A for any candidate, granting the LAN scopes.
func newInvitation(ctx context.Context, s *Session) (id, secret, pin string, err error) {
	inv := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "qr", "grantedScopes": lanScopes,
	}}))
	if inv == nil {
		return "", "", "", errors.New("createPairingInvitation did not pass")
	}
	return str(inv, "invitationId"), str(inv, "secret"), str(inv, "spkiFingerprint"), nil
}

// pairPeerVia starts pairPeer on the instance behind inv and waits for its job to end.
func pairPeerVia(ctx context.Context, s *Session, inv *invoke.Invoker, addr, invitationID, secret, pin string) (map[string]any, error) {
	started := s.CallVia(ctx, inv, "pairPeer", invoke.Input{Body: map[string]any{
		"address": addr, "invitationId": invitationID, "secret": secret, "spkiFingerprint": pin,
	}})
	id, err := startJob(started, "pairPeer")
	if err != nil {
		return nil, err
	}
	return awaitJobVia(ctx, s, inv, id)
}

// runPullVia starts runSync pull from the peer over the instance behind inv, waits for the job, and sums
// the imported count of its SyncTransferItemResult items.
func runPullVia(ctx context.Context, s *Session, inv *invoke.Invoker, peerID string) (map[string]any, int, error) {
	started := s.CallVia(ctx, inv, "runSync", invoke.Input{Body: map[string]any{
		"peerIds": []string{peerID}, "direction": "pull", "catalogueOnly": false, "encoding": map[string]any{"format": "flac"},
	}})
	id, err := startJob(started, "runSync")
	if err != nil {
		return nil, 0, err
	}
	job, err := awaitJobVia(ctx, s, inv, id)
	if err != nil {
		return job, 0, err
	}
	imported, err := importedTotalVia(ctx, s, inv, id)
	return job, imported, err
}

// importedTotalVia sums the imported count over the transfer items of one job.
func importedTotalVia(ctx context.Context, s *Session, inv *invoke.Invoker, jobID string) (int, error) {
	res := s.CallVia(ctx, inv, "listJobItems", invoke.Input{PathParams: map[string]string{"id": jobID}})
	page := resultOf(res)
	if page == nil {
		return 0, fmt.Errorf("listJobItems did not pass: %s", res.Message)
	}
	items, _ := page["items"].([]any)
	total := 0
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		result := mapField(item, "result")
		if str(result, "kind") != "syncTransferItemResult" {
			continue
		}
		n, _ := result["imported"].(float64)
		total += int(n)
	}
	return total, nil
}

// pauseReasonsVia returns the pauseReason of every transfer item of one job that carries one.
func pauseReasonsVia(ctx context.Context, s *Session, inv *invoke.Invoker, jobID string) ([]string, error) {
	res := s.CallVia(ctx, inv, "listJobItems", invoke.Input{PathParams: map[string]string{"id": jobID}})
	page := resultOf(res)
	if page == nil {
		return nil, fmt.Errorf("listJobItems did not pass: %s", res.Message)
	}
	items, _ := page["items"].([]any)
	var out []string
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if reason := str(mapField(item, "result"), "pauseReason"); reason != "" {
			out = append(out, reason)
		}
	}
	return out, nil
}

// awaitJobVia polls getJob on the instance behind inv until the job is terminal.
func awaitJobVia(ctx context.Context, s *Session, inv *invoke.Invoker, jobID string) (map[string]any, error) {
	var last map[string]any
	err := pollUntil(ctx, realClock{}, jobTimeout, jobInterval, func(ctx context.Context) (bool, error) {
		res := s.CallVia(ctx, inv, "getJob", invoke.Input{PathParams: map[string]string{"id": jobID}})
		job := resultOf(res)
		if job == nil {
			return false, fmt.Errorf("getJob %s: %s", jobID, res.Message)
		}
		last = job
		return jobTerminal(str(job, "status")), nil
	})
	if err != nil {
		return last, fmt.Errorf("job %s: %w", jobID, err)
	}
	return last, nil
}

// trackLibrary is the track list of one instance: how many tracks it returned and their titles.
type trackLibrary struct {
	count  int
	titles []string
}

// libraryVia lists the tracks of the instance behind inv.
func libraryVia(ctx context.Context, s *Session, inv *invoke.Invoker) (trackLibrary, error) {
	res := s.CallVia(ctx, inv, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	page := resultOf(res)
	if page == nil {
		return trackLibrary{}, fmt.Errorf("listTracks did not pass: %s", res.Message)
	}
	items, _ := page["items"].([]any)
	lib := trackLibrary{count: len(items)}
	for _, raw := range items {
		if item, ok := raw.(map[string]any); ok {
			if title := str(item, "title"); title != "" {
				lib.titles = append(lib.titles, title)
			}
		}
	}
	return lib, nil
}

// listedDeviceRoles returns the roles of a device in the device list of the instance behind inv.
func listedDeviceRoles(ctx context.Context, s *Session, inv *invoke.Invoker, deviceID string) ([]string, bool, error) {
	res := s.CallVia(ctx, inv, "listDevices", invoke.Input{})
	page := resultOf(res)
	if page == nil {
		return nil, false, fmt.Errorf("listDevices did not pass: %s", res.Message)
	}
	items, _ := page["items"].([]any)
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if str(item, "deviceId") != deviceID {
			continue
		}
		var roles []string
		rawRoles, _ := item["roles"].([]any)
		for _, r := range rawRoles {
			if role, ok := r.(string); ok {
				roles = append(roles, role)
			}
		}
		return roles, true, nil
	}
	return nil, false, nil
}

// flipFirstChar returns pin with its first character changed, so it is never the same pin.
func flipFirstChar(pin string) string {
	if pin == "" {
		return "A"
	}
	if pin[0] == 'A' {
		return "B" + pin[1:]
	}
	return "A" + pin[1:]
}

// missingTitles returns the titles of want that are absent from have.
func missingTitles(want, have []string) []string {
	seen := make(map[string]bool, len(have))
	for _, t := range have {
		seen[t] = true
	}
	var out []string
	for _, t := range want {
		if !seen[t] {
			out = append(out, t)
		}
	}
	return out
}

// uniqueStrings returns the distinct values of in, in order.
func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// hasString reports whether list contains want.
func hasString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
