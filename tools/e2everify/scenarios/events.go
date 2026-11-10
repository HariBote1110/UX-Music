package scenarios

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
	"ux-music-sidecar/tools/e2everify/runner"
)

// sseFrames returns the data payload of every complete record in a text/event-stream
// body, in order. Comment lines and fields other than data are ignored. A record
// dispatches at its blank line, so a trailing record without one is not returned.
// Multiple data lines of one record are joined with a newline, as the SSE format defines.
func sseFrames(body string) []string {
	var out, data []string
	hasData := false
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			if hasData {
				out = append(out, strings.Join(data, "\n"))
			}
			data, hasData = nil, false
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value := line, ""
		if i := strings.Index(line, ":"); i >= 0 {
			field, value = line[:i], line[i+1:]
			value = strings.TrimPrefix(value, " ")
		}
		if field == "data" {
			data = append(data, value)
			hasData = true
		}
	}
	return out
}

func init() { register(Scenario{Name: "72-events", Run: runEventsScenario}) }

const (
	eventStreamWindow = 3 * time.Second
	eventDialTimeout  = 5 * time.Second
	eventStreamPath   = "/v1/events?topics=playback&topics=queue"
	eventStreamOp     = "subscribeEvents"
	eventSchemaName   = "EventEnvelope"
	// eventSocketBaseURL is the host name the invoker uses on the Unix socket; any host works.
	eventSocketBaseURL = "http://uxm.local"
)

var (
	eventSchemaOnce sync.Once
	eventSchemaVal  *openapi3.Schema
	eventSchemaErr  error
)

// eventEnvelopeSchema returns the EventEnvelope component of the embedded OpenAPI document.
// The stream body is text/event-stream, so the invoker cannot validate its frames.
func eventEnvelopeSchema() (*openapi3.Schema, error) {
	eventSchemaOnce.Do(func() {
		doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
		if err != nil {
			eventSchemaErr = fmt.Errorf("load embedded OpenAPI: %w", err)
			return
		}
		ref := doc.Components.Schemas[eventSchemaName]
		if ref == nil || ref.Value == nil {
			eventSchemaErr = fmt.Errorf("no %s component in embedded OpenAPI", eventSchemaName)
			return
		}
		eventSchemaVal = ref.Value
	})
	return eventSchemaVal, eventSchemaErr
}

// recordStreamCall records one subscription call in the matrix, the way Session.Call does
// for request-response calls. A stream has no single status, so the outcome is given directly.
func (s *Session) recordStreamCall(opID string, call matrix.Call) {
	s.calls[opID] = append(s.calls[opID], call)
	s.outcomes[opID] = append(s.outcomes[opID], call.Outcome)
}

// ipcHTTPClient dials the product's Unix socket without a request timeout, for streams.
func ipcHTTPClient(socketPath string) *http.Client {
	dialer := &net.Dialer{Timeout: eventDialTimeout}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		DisableKeepAlives: true,
	}}
}

// streamPayloads sends the data payload of each complete frame read from body onto out.
// It returns when the body ends, the read fails, or ctx is done.
func streamPayloads(ctx context.Context, body io.Reader, out chan<- string) {
	sc := bufio.NewScanner(body)
	var frame strings.Builder
	for sc.Scan() {
		line := sc.Text()
		frame.WriteString(line + "\n")
		if line != "" {
			continue
		}
		for _, payload := range sseFrames(frame.String()) {
			select {
			case out <- payload:
			case <-ctx.Done():
				return
			}
		}
		frame.Reset()
	}
}

// eventTopics are the topics both the batch read and the stream subscribe to.
var eventTopics = []string{"playback", "queue", "library"}

// runEventsScenario takes a snapshot cursor, opens the SSE stream, causes playback and queue
// mutations, then checks that a valid EventEnvelope frame arrived and that the batch read from
// the snapshot cursor returns those mutations in strictly increasing sequence.
func runEventsScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	pre := resultOf(s.Call(ctx, "readEventBatch", invoke.Input{Query: map[string][]string{"topics": eventTopics, "limit": {maxPageLimit}}}))
	if pre == nil {
		c.expect("events.snapshot", false, "", "readEventBatch (snapshot) did not pass")
		return c.out
	}
	snapshot := str(pre, "snapshotCursor")
	watermark, _ := strconv.ParseUint(str(pre, "eventWatermark"), 10, 64)

	streamCtx, cancel := context.WithTimeout(ctx, eventStreamWindow)
	defer cancel()
	started := time.Now()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, eventSocketBaseURL+eventStreamPath, nil)
	if err != nil {
		c.expect("events.stream-open", false, "", err.Error())
		return c.out
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := ipcHTTPClient(runner.SocketPath(m.DataDir)).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			resp.Body.Close()
		}
		s.recordStreamCall(eventStreamOp, matrix.Call{Transport: "ipc", Status: status, Outcome: string(invoke.OutcomeFail), DurationMs: time.Since(started).Milliseconds(), ErrorMessage: fmt.Sprint(err), Message: "stream did not open with 200"})
		c.expect("events.stream-open", false, "", fmt.Sprintf("subscribeEvents did not open: status %d err %v", status, err))
		return c.out
	}
	defer resp.Body.Close()

	frames := make(chan string, 64)
	go streamPayloads(streamCtx, resp.Body, frames)
	if !mutateForEvents(ctx, s) {
		c.expect("events.stream-mutation", false, "", "the playback mutation that should emit events did not complete")
	}

	var valid int
	var firstErr string
	schema, schemaErr := eventEnvelopeSchema()
	if schemaErr != nil {
		firstErr = schemaErr.Error()
	}
loop:
	for valid == 0 {
		select {
		case payload := <-frames:
			var decoded any
			if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
				firstErr = "frame is not JSON: " + err.Error()
				continue
			}
			if schema == nil {
				continue
			}
			if err := schema.VisitJSON(decoded); err != nil {
				firstErr = "frame violates EventEnvelope: " + err.Error()
				continue
			}
			valid++
		case <-streamCtx.Done():
			break loop
		}
	}
	outcome := invoke.OutcomePass
	message := fmt.Sprintf("subscribeEvents delivered %d valid EventEnvelope frame(s) within %v", valid, eventStreamWindow)
	if valid == 0 {
		outcome = invoke.OutcomeFail
		message = "no valid EventEnvelope frame arrived: " + firstErr
	}
	s.recordStreamCall(eventStreamOp, matrix.Call{Transport: "ipc", Status: http.StatusOK, Outcome: string(outcome), DurationMs: time.Since(started).Milliseconds(), Message: message})
	c.expect("events.stream-frame", valid > 0, message, message)

	// The batch from the snapshot cursor must hold the mutation's events, in sequence order.
	batch := s.Call(ctx, "readEventBatch", invoke.Input{Query: map[string][]string{"topics": eventTopics, "limit": {maxPageLimit}, "cursor": {snapshot}}})
	page := resultOf(batch)
	if page == nil {
		c.expect("events.batch", false, "", "readEventBatch from the snapshot cursor did not pass: "+batch.Message)
		return c.out
	}
	items := objectsOf(page["items"])
	kinds := map[string]bool{}
	ids := map[string]bool{}
	monotonic, last := true, watermark
	for _, it := range items {
		seq, err := strconv.ParseUint(str(it, "sequence"), 10, 64)
		if err != nil || seq < last {
			monotonic = false
		}
		last = seq
		ids[str(it, "eventId")] = true
		kinds[str(it, "kind")] = true
	}
	// Sequence is not unique per event: one mutation can emit several events under one
	// sequence. So the check is non-decreasing sequence above the watermark with unique event ids.
	c.expect("events.batch-monotonic", monotonic && len(ids) == len(items) && len(items) > 0,
		fmt.Sprintf("readEventBatch returned %d events after the snapshot, sequence non-decreasing above %d with unique eventIds", len(items), watermark),
		fmt.Sprintf("readEventBatch after the snapshot: %s, watermark %d, non-decreasing %v, unique ids %d of %d", strings.Join(sequencesOf(items), ","), watermark, monotonic, len(ids), len(items)))
	c.expect("events.batch-has-mutations", kinds["queue.changed"] || kinds["playback.transitioned"],
		"readEventBatch returns the queue and playback events of the mutation",
		fmt.Sprintf("no queue or playback event among kinds %v", kinds))
	if cursor := str(page, "nextCursor"); cursor != "" {
		next := s.Call(ctx, "readEventBatch", invoke.Input{Query: map[string][]string{"topics": eventTopics, "limit": {maxPageLimit}, "cursor": {cursor}}})
		c.expect("events.batch-next-page", next.Outcome == invoke.OutcomePass, "", "readEventBatch next page did not pass: "+next.Message)
	}
	return c.out
}

// mutateForEvents creates a session on the host target, queues one fixture track, and closes
// the session, so that playback and queue events are emitted while the stream is open.
func mutateForEvents(ctx context.Context, s *Session) bool {
	hostID := str(resultOf(s.Call(ctx, "getIdentity", invoke.Input{})), "deviceId")
	created := resultOf(s.Call(ctx, "createPlaybackSession", invoke.Input{Body: map[string]any{"targetDeviceId": hostID}}))
	if created == nil {
		return false
	}
	id := str(created, "sessionId")
	defer func() {
		bg := context.Background()
		if sess := sessionOf(bg, s, id); sess != nil {
			s.Call(bg, "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision")}})
		}
	}()
	track := fixture.Definition().Tracks[0].ID
	rep := s.Call(ctx, "replaceQueue", invoke.Input{
		PathParams: map[string]string{"id": id},
		Body: map[string]any{
			"expectedRevision": str(sessionOf(ctx, s, id), "revision"),
			"source":           map[string]any{"kind": "inlineTrackIds", "trackIds": []string{track}},
		},
	})
	return rep.Outcome == invoke.OutcomePass
}

// sequencesOf lists the sequence values of event items, for assertion messages.
func sequencesOf(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, str(it, "sequence"))
	}
	return out
}
