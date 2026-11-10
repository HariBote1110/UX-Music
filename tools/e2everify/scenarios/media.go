package scenarios

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/runner"
)

func init() { register(Scenario{Name: "74-media", Run: runMediaScenario}) }

const (
	mediaRangeBytes = 1024
	mediaCallWindow = 10 * time.Second
	playCountWindow = 5 * time.Second
)

// rawSocketRequest sends one request over the product's Unix socket and reads the whole body.
// The invoker cannot classify binary or header-only responses, so transfers are checked here.
func rawSocketRequest(ctx context.Context, sock, method, target string, headers map[string]string) (*http.Response, []byte, error) {
	cctx, cancel := context.WithTimeout(ctx, mediaCallWindow)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, method, eventSocketBaseURL+target, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := ipcHTTPClient(sock).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp, body, err
}

// recordRawCall records a call made through rawSocketRequest, with the outcome decided by the caller.
func (s *Session) recordRawCall(opID string, status int, passed bool, started time.Time, message string) {
	outcome := invoke.OutcomeFail
	if passed {
		outcome = invoke.OutcomePass
	}
	s.recordStreamCall(opID, matrix.Call{Transport: "ipc", Status: status, Outcome: string(outcome), DurationMs: time.Since(started).Milliseconds(), Message: message})
}

// runMediaScenario resolves the first fixture track, reads the bytes and headers through the
// returned lease, checks them against the file on disk, prefetches a session queue, and appends
// a play observation whose count shows up in the history and the track statistics.
func runMediaScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	sock := runner.SocketPath(m.DataDir)
	track := fixture.Definition().Tracks[0]
	disk, err := os.ReadFile(filepath.Join(m.MusicDir, track.Stem+".wav"))
	if err != nil {
		c.expect("media.fixture-file", false, "", "read fixture audio: "+err.Error())
		return c.out
	}
	wantSum := sha256Hex(disk)

	res := s.Call(ctx, "resolveMedia", invoke.Input{Body: map[string]any{
		"resource":         map[string]any{"kind": "track", "trackId": track.ID},
		"acceptedProfiles": []string{"original"},
		"purpose":          "playback",
	}})
	ready := resultOf(res)
	if str(ready, "kind") != "ready" {
		c.expect("media.resolve-ready", false, "", fmt.Sprintf("resolveMedia did not return ready: %s (%v)", res.Message, ready))
		return c.out
	}
	c.expect("media.resolve-readback", str(ready, "sha256") == wantSum && str(ready, "byteSize") == strconv.Itoa(len(disk)),
		"resolveMedia reports the fixture file's size and sha256",
		fmt.Sprintf("resolution sha256=%s byteSize=%s; disk sha256=%s size=%d", str(ready, "sha256"), str(ready, "byteSize"), wantSum, len(disk)))

	lease, _ := ready["lease"].(map[string]any)
	leaseURL := str(lease, "url")
	if leaseURL == "" {
		c.expect("media.lease", false, "", "resolveMedia returned no lease url")
		return c.out
	}

	// readMedia: whole file, then the first bytes by range.
	started := time.Now()
	resp, body, err := rawSocketRequest(ctx, sock, http.MethodGet, leaseURL, nil)
	fullOK := err == nil && resp.StatusCode == http.StatusOK && sha256Hex(body) == wantSum
	s.recordRawCall("readMedia", statusOf(resp), fullOK, started, fmt.Sprintf("full read: status %d, %d bytes, err %v", statusOf(resp), len(body), err))
	c.expect("media.read-full", fullOK, "readMedia returns the fixture bytes (sha256 equal)", fmt.Sprintf("full read: status %d, %d bytes, err %v", statusOf(resp), len(body), err))

	started = time.Now()
	resp, body, err = rawSocketRequest(ctx, sock, http.MethodGet, leaseURL, map[string]string{"Range": firstBytesRange(mediaRangeBytes)})
	rangeOK := err == nil && resp.StatusCode == http.StatusPartialContent && len(body) == mediaRangeBytes && string(body) == string(disk[:mediaRangeBytes])
	s.recordRawCall("readMedia", statusOf(resp), rangeOK, started, fmt.Sprintf("range read: status %d, %d bytes, err %v", statusOf(resp), len(body), err))
	c.expect("media.read-range", rangeOK, "readMedia answers the first 1024 bytes with 206", fmt.Sprintf("range read: status %d, %d bytes, err %v", statusOf(resp), len(body), err))

	// inspectMedia: headers only, checked against the resolution.
	started = time.Now()
	resp, _, err = rawSocketRequest(ctx, sock, http.MethodHead, leaseURL, nil)
	headOK := err == nil && resp.StatusCode == http.StatusOK && resp.Header.Get("Content-Length") == strconv.Itoa(len(disk)) && resp.Header.Get("ETag") == str(ready, "etag")
	s.recordRawCall("inspectMedia", statusOf(resp), headOK, started, fmt.Sprintf("HEAD: status %d, Content-Length %q, ETag %q, err %v", statusOf(resp), resp.Header.Get("Content-Length"), resp.Header.Get("ETag"), err))
	c.expect("media.inspect-headers", headOK, "inspectMedia returns the Content-Length and ETag of the resolution", fmt.Sprintf("HEAD: status %d, err %v", statusOf(resp), err))

	c.out = append(c.out, playPrefetchAndObservation(ctx, s, m)...)
	return c.out
}

// statusOf returns the HTTP status of a response, or 0 when there is none.
func statusOf(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

// playPrefetchAndObservation plans a prefetch for a short-lived session and appends one play
// observation for the first fixture track, reading the history and the track statistics back.
func playPrefetchAndObservation(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	hostID := str(resultOf(s.Call(ctx, "getIdentity", invoke.Input{})), "deviceId")
	track := fixture.Definition().Tracks[0]
	fixtureIDs := make([]string, 0, 4)
	for _, t := range fixture.Definition().Tracks[:4] {
		fixtureIDs = append(fixtureIDs, t.ID)
	}

	created := resultOf(s.Call(ctx, "createPlaybackSession", invoke.Input{Body: map[string]any{"targetDeviceId": hostID}}))
	if created == nil {
		c.expect("media.prefetch-session", false, "", "createPlaybackSession did not pass for the prefetch")
	} else {
		id := str(created, "sessionId")
		defer func() {
			bg := context.Background()
			if sess := sessionOf(bg, s, id); sess != nil {
				s.Call(bg, "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision")}})
			}
		}()
		s.Call(ctx, "replaceQueue", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
			"expectedRevision": str(sessionOf(ctx, s, id), "revision"),
			"source":           map[string]any{"kind": "inlineTrackIds", "trackIds": fixtureIDs},
		}})
		plan := s.Call(ctx, "planPrefetch", invoke.Input{Body: map[string]any{"sessionId": id}})
		pres := resultOf(plan)
		c.expect("media.prefetch-plan", pres != nil && str(pres, "planId") != "" && (len(objectsOf(pres["items"])) > 0 || pres["itemsPageRef"] != nil),
			"planPrefetch returns a plan with a planId and items for the queue",
			fmt.Sprintf("planPrefetch: %s (%v)", plan.Message, pres))
	}

	before := trackPlayCount(ctx, s, track.ID)
	obsID := fmt.Sprintf("e2e74-obs-%d", time.Now().UnixNano())
	seq := strconv.FormatInt(time.Now().UnixNano(), 10)
	ack := resultOf(s.Call(ctx, "appendPlayObservations", invoke.Input{Body: map[string]any{"observations": []any{map[string]any{
		"observationId":       obsID,
		"originDeviceId":      hostID,
		"deviceSequence":      seq,
		"occurredAt":          time.Now().UTC().Format(time.RFC3339),
		"trackId":             track.ID,
		"elapsedMilliseconds": 1000,
		"finishReason":        "ended",
	}}}}))
	applied := false
	for _, r := range objectsOf(ack["receipts"]) {
		if str(r, "observationId") == obsID && str(r, "status") == "applied" {
			applied = true
		}
	}
	c.expect("media.observation-receipt", applied, "appendPlayObservations applies the observation",
		fmt.Sprintf("observation %s not applied: receipts %v", obsID, ack["receipts"]))

	hist := resultOf(s.Call(ctx, "listPlayHistory", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}}))
	counted := ""
	for _, e := range objectsOf(hist["items"]) {
		if obs, _ := e["observation"].(map[string]any); str(obs, "observationId") == obsID {
			counted = str(e, "countContribution")
		}
	}
	c.expect("media.history-readback", counted == "counted", "listPlayHistory shows the observation as counted",
		fmt.Sprintf("history contribution for %s is %q", obsID, counted))

	// The statistics projection may update after the history entry, so poll for the rise.
	after := before
	pollErr := pollUntil(ctx, realClock{}, playCountWindow, jobInterval, func(ctx context.Context) (bool, error) {
		after = trackPlayCount(ctx, s, track.ID)
		return before >= 0 && after == before+1, nil
	})
	c.expect("media.play-count-readback", pollErr == nil,
		"getTrack playCount rises by one after the observation",
		fmt.Sprintf("playCount before %d, after %d (%v); listTracks shows %d", before, after, pollErr, listedPlayCount(ctx, s, track.ID)))
	return c.out
}

// trackPlayCount reads statistics.playCount of a track, or -1 when it cannot be read.
func trackPlayCount(ctx context.Context, s *Session, trackID string) int {
	track := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": trackID}}))
	stats, _ := track["statistics"].(map[string]any)
	n, err := strconv.Atoi(str(stats, "playCount"))
	if err != nil {
		return -1
	}
	return n
}

// firstBytesRange returns the Range header that asks for the first n bytes (inclusive end).
func firstBytesRange(n int) string { return fmt.Sprintf("bytes=0-%d", n-1) }

// listedPlayCount reads statistics.playCount of one track from listTracks, or -1 when absent.
func listedPlayCount(ctx context.Context, s *Session, trackID string) int {
	res := s.Call(ctx, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	for _, it := range objectsOf(resultOf(res)["items"]) {
		if str(it, "id") != trackID {
			continue
		}
		stats, _ := it["statistics"].(map[string]any)
		if n, err := strconv.Atoi(str(stats, "playCount")); err == nil {
			return n
		}
	}
	return -1
}
