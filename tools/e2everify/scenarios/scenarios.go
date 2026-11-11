// Package scenarios drives the read-only smoke run: the migration check, then
// every parameterless GET query operation, then GET query operations keyed by a
// single {id} whose id comes from the matching list operation.
package scenarios

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

const (
	callTimeout        = 20 * time.Second
	legacyMigratedLine = "legacy library migrated"
	queryCallClass     = "query"
	getMethod          = "GET"
	maxPageLimit       = "200"
)

// Session records every call made during a run, keyed by operationId.
type Session struct {
	inv      *invoke.Invoker
	logPath  string
	process  ProcessState
	calls    map[string][]matrix.Call
	outcomes map[string][]string
	notes    map[string]string
	readOnly bool
	parity   parityState
	binary   string
}

// ProcessState is what a scenario may ask about the product child it is testing.
type ProcessState interface {
	Exited() bool
	ExitedCleanly() bool
	// SocketPath is the IPC socket file the product listens on.
	SocketPath() string
}

// WatchProcess gives scenarios access to the product child, for lifecycle assertions.
func (s *Session) WatchProcess(p ProcessState) { s.process = p }

// LogPath is the product's combined stdout and stderr log, for assertions about startup lines.
func (s *Session) LogPath() string { return s.logPath }

// SetBinary records the product binary, so a scenario can start a second instance of it.
func (s *Session) SetBinary(path string) { s.binary = path }

// CallVia invokes one operation over the given invoker, which may belong to another product
// instance, and records it in the same matrix.
func (s *Session) CallVia(ctx context.Context, inv *invoke.Invoker, opID string, in invoke.Input) invoke.Result {
	return s.do(ctx, inv, opID, in, true)
}

// Process returns the watched product child, or nil.
func (s *Session) Process() ProcessState { return s.process }

// NewSession wraps an invoker and starts an empty record.
func NewSession(inv *invoke.Invoker) *Session {
	return &Session{
		inv:      inv,
		calls:    map[string][]matrix.Call{},
		outcomes: map[string][]string{},
		notes:    map[string]string{},
	}
}

// Call invokes one operation over IPC, records the outcome, and returns the raw result.
func (s *Session) Call(ctx context.Context, opID string, in invoke.Input) invoke.Result {
	return s.do(ctx, s.inv, opID, in, true)
}

// CallLAN invokes one operation over the given LAN invoker and records it in the same matrix.
func (s *Session) CallLAN(ctx context.Context, lan *invoke.Invoker, opID string, in invoke.Input) invoke.Result {
	return s.do(ctx, lan, opID, in, true)
}

// ProbeLAN is Probe over a LAN invoker: the call is not recorded in the matrix.
func (s *Session) ProbeLAN(ctx context.Context, lan *invoke.Invoker, opID string, in invoke.Input) invoke.Result {
	return s.do(ctx, lan, opID, in, false)
}

// do runs one call through inv with the call timeout and, when record is set, adds it to the matrix.
func (s *Session) do(ctx context.Context, inv *invoke.Invoker, opID string, in invoke.Input, record bool) invoke.Result {
	s.guardReadOnly(opID)
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res := inv.Invoke(cctx, opID, in)
	if record {
		s.recordResult(opID, res)
	}
	return res
}

func (s *Session) recordResult(opID string, res invoke.Result) {
	s.calls[opID] = append(s.calls[opID], matrix.Call{
		Transport:    res.Transport,
		RequestID:    res.RequestID,
		Status:       res.Status,
		ErrorCode:    res.ErrorCode,
		DurationMs:   res.Duration.Milliseconds(),
		Outcome:      string(res.Outcome),
		SchemaError:  res.SchemaError,
		ErrorMessage: res.ErrorMessage,
		Message:      res.Message,
	})
	s.outcomes[opID] = append(s.outcomes[opID], string(res.Outcome))
}

// Calls returns the recorded calls of one operation.
func (s *Session) Calls(opID string) []matrix.Call { return s.calls[opID] }

// Outcomes returns the recorded outcomes of one operation.
func (s *Session) Outcomes(opID string) []string { return s.outcomes[opID] }

// Note explains why an operation was not called, when that is not obvious.
func (s *Session) Note(opID string) string { return s.notes[opID] }

func (s *Session) setNote(opID, note string) { s.notes[opID] = note }

// noteIfUnset records a note only when no scenario has already explained the operation.
func (s *Session) noteIfUnset(opID, note string) {
	if _, ok := s.notes[opID]; !ok {
		s.notes[opID] = note
	}
}

// Scenario is one write-flow check registered by a domain file's init.
type Scenario struct {
	Name string
	// Final scenarios run after the smoke, last, because they end the product process.
	Final bool
	// ReadOnly marks a scenario that only sends GET, HEAD or the copy-mode allow-list.
	// Copy mode runs only these scenarios (plus the migration check and the smoke).
	ReadOnly bool
	Run      func(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion
}

var registered []Scenario

// register adds a scenario. It is called from init in each domain file.
func register(sc Scenario) { registered = append(registered, sc) }

// Run executes the migration check, every registered scenario in name order,
// and the read-only smoke last, so that smoke also sees the jobs and ids the
// scenarios created. It returns the assertions of the migration check and the scenarios.
func Run(ctx context.Context, s *Session, m fixture.Manifest, processLog string) []matrix.Assertion {
	s.logPath = processLog
	// The fixture counts and the one-time migration line describe the generated data;
	// a copy of real data has no such fixture, so copy mode skips this check.
	var assertions []matrix.Assertion
	if !s.ReadOnly() {
		assertions = migrationCheck(ctx, s, m, processLog)
	}
	normal, final := selectScenarios(registered, s.ReadOnly())
	assertions = append(assertions, runScenarios(ctx, s, m, normal)...)
	guardSection(ctx, s, func() { smoke(ctx, s) }, &assertions)
	assertions = append(assertions, runScenarios(ctx, s, m, final)...)
	return assertions
}

// selectScenarios splits the registered scenarios into normal and final groups. In
// copy mode (readOnly) only the ReadOnly scenarios are kept.
func selectScenarios(list []Scenario, readOnly bool) (normal, final []Scenario) {
	kept := make([]Scenario, 0, len(list))
	for _, sc := range list {
		if readOnly && !sc.ReadOnly {
			continue
		}
		kept = append(kept, sc)
	}
	return orderScenarios(kept)
}

// guardSection runs fn and turns a copy-mode violation or any panic into a failed assertion.
func guardSection(ctx context.Context, s *Session, fn func(), out *[]matrix.Assertion) {
	defer func() {
		if r := recover(); r != nil {
			if a, ok := violationAssertion(r); ok {
				*out = append(*out, a)
				return
			}
			*out = append(*out, matrix.Assertion{Name: "smoke.panic", Pass: false, Message: fmt.Sprintf("smoke panicked: %v", r)})
		}
	}()
	fn()
}

// orderScenarios splits the scenarios into those that run before the smoke and the
// Final ones that run after it. Each group is sorted by name.
func orderScenarios(list []Scenario) (normal, final []Scenario) {
	sorted := append([]Scenario(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for _, sc := range sorted {
		if sc.Final {
			final = append(final, sc)
		} else {
			normal = append(normal, sc)
		}
	}
	return normal, final
}

// runScenarios runs the scenarios sorted by name. A panic in one scenario becomes
// a failed "<name>.panic" assertion and does not stop the others.
func runScenarios(ctx context.Context, s *Session, m fixture.Manifest, list []Scenario) []matrix.Assertion {
	sorted := append([]Scenario(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var out []matrix.Assertion
	for _, sc := range sorted {
		out = append(out, runOne(ctx, s, m, sc)...)
	}
	return out
}

func runOne(ctx context.Context, s *Session, m fixture.Manifest, sc Scenario) (out []matrix.Assertion) {
	defer func() {
		if r := recover(); r != nil {
			if a, ok := violationAssertion(r); ok {
				out = append(out, a)
				return
			}
			out = append(out, matrix.Assertion{
				Name:    sc.Name + ".panic",
				Pass:    false,
				Message: fmt.Sprintf("scenario panicked: %v", r),
			})
		}
	}()
	return sc.Run(ctx, s, m)
}

// Probe calls an operation without recording it in the matrix. Use it only for a
// deliberate error path, so that an expected failure is not counted as the operation's result.
func (s *Session) Probe(ctx context.Context, opID string, in invoke.Input) invoke.Result {
	return s.do(ctx, s.inv, opID, in, false)
}

func migrationCheck(ctx context.Context, s *Session, m fixture.Manifest, processLog string) []matrix.Assertion {
	var out []matrix.Assertion
	counts := []struct {
		name, op string
		want     int
	}{
		{"migration.tracks", "listTracks", m.TrackCount},
		{"migration.albums", "listAlbums", m.AlbumCount},
		{"migration.artists", "listArtists", m.ArtistCount},
		{"migration.playlists", "listPlaylists", m.PlaylistCount},
	}
	for _, c := range counts {
		res := s.Call(ctx, c.op, invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
		out = append(out, countAssertion(c.name, c.op, res, c.want))
	}
	out = append(out, logAssertion(processLog))
	return out
}

func countAssertion(name, op string, res invoke.Result, want int) matrix.Assertion {
	if res.Outcome != invoke.OutcomePass {
		return matrix.Assertion{Name: name, Pass: false, Message: fmt.Sprintf("%s did not succeed: %s (code %q)", op, res.Message, res.ErrorCode)}
	}
	items, ok := itemIDs(res.Decoded)
	if !ok {
		return matrix.Assertion{Name: name, Pass: false, Message: op + ": response has no items array"}
	}
	if next := nextCursor(res.Decoded); next != "" {
		return matrix.Assertion{Name: name, Pass: false, Message: fmt.Sprintf("%s returned a nextCursor; %d items fit in one page of %s", op, len(items), maxPageLimit)}
	}
	if len(items) != want {
		return matrix.Assertion{Name: name, Pass: false, Message: fmt.Sprintf("%s returned %d items, fixture has %d", op, len(items), want)}
	}
	return matrix.Assertion{Name: name, Pass: true, Message: fmt.Sprintf("%s returned %d items as the fixture defines", op, want)}
}

func logAssertion(processLog string) matrix.Assertion {
	raw, err := os.ReadFile(processLog)
	if err != nil {
		return matrix.Assertion{Name: "migration.log", Pass: false, Message: "read process log: " + err.Error()}
	}
	if !strings.Contains(string(raw), legacyMigratedLine) {
		return matrix.Assertion{Name: "migration.log", Pass: false, Message: fmt.Sprintf("process log has no %q line", legacyMigratedLine)}
	}
	return matrix.Assertion{Name: "migration.log", Pass: true, Message: fmt.Sprintf("process log contains %q", legacyMigratedLine)}
}

// smoke calls every parameterless GET query operation, follows one page, and then
// calls {id} operations using ids from their list operation.
func smoke(ctx context.Context, s *Session) {
	idsByCollection := map[string][]string{}
	for _, op := range registry.Operations {
		if ctx.Err() != nil {
			return
		}
		if !isReadQuery(op) || strings.Contains(op.Path, "{") {
			continue
		}
		if req := s.requiredQueryNote(op.ID); req != "" {
			s.noteIfUnset(op.ID, req)
			continue
		}
		res := s.Call(ctx, op.ID, invoke.Input{})
		if cursor := nextCursor(res.Decoded); cursor != "" {
			s.Call(ctx, op.ID, invoke.Input{Query: map[string][]string{"cursor": {cursor}}})
		}
		if ids, ok := itemIDs(res.Decoded); ok {
			idsByCollection[strings.TrimPrefix(op.Path, "/v1/")] = ids
		}
	}
	for _, op := range registry.Operations {
		if ctx.Err() != nil {
			return
		}
		if !isReadQuery(op) || !strings.Contains(op.Path, "{") {
			continue
		}
		name, collection, ok := singleIDPath(op.Path)
		if !ok {
			s.noteIfUnset(op.ID, singleIDNote(op.Path))
			continue
		}
		if req := s.requiredQueryNote(op.ID); req != "" {
			s.noteIfUnset(op.ID, req)
			continue
		}
		ids := idsByCollection[collection]
		if len(ids) == 0 {
			s.noteIfUnset(op.ID, fmt.Sprintf("no id: the list operation for %q returned no items in this run", collection))
			continue
		}
		id := ids[0]
		if strings.Contains(op.Path, "/lyrics") {
			chosen, ok := chooseLyricsTrack(ids, func(candidate string) bool {
				return s.lyricsAvailable(ctx, candidate)
			})
			if !ok {
				s.noteIfUnset(op.ID, fmt.Sprintf("no track with lyrics in the first %d", maxLyricsProbes))
				continue
			}
			id = chosen
		}
		s.Call(ctx, op.ID, invoke.Input{PathParams: map[string]string{name: id}})
	}
}

// maxLyricsProbes bounds how many tracks the lyrics operations probe for lyrics.
const maxLyricsProbes = 200

// chooseLyricsTrack returns the first of the first maxLyricsProbes ids for which
// available reports true. It stops probing at the first hit.
func chooseLyricsTrack(ids []string, available func(id string) bool) (string, bool) {
	for i, id := range ids {
		if i >= maxLyricsProbes {
			break
		}
		if available(id) {
			return id, true
		}
	}
	return "", false
}

// lyricsAvailable probes getLyrics for one track without recording the call and
// reports whether the product says the track has lyrics.
func (s *Session) lyricsAvailable(ctx context.Context, trackID string) bool {
	r := resultOf(s.Probe(ctx, "getLyrics", invoke.Input{PathParams: map[string]string{"id": trackID}}))
	available, _ := r["available"].(bool)
	return available
}

// requiredQueryNote returns a reason when the operation needs query parameters
// that the default input does not supply. Such calls would only test the harness.
func (s *Session) requiredQueryNote(opID string) string {
	req := s.inv.RequiredQueryParams(opID)
	if len(req) == 0 {
		return ""
	}
	return "required query parameter(s) " + strings.Join(req, ", ") + " not supplied by the V1-a default input"
}

func isReadQuery(op registry.Operation) bool {
	return op.CallClass == queryCallClass && op.Method == getMethod
}

// singleIDPath recognises /v1/<collection>/{name} and /v1/<collection>/{name}/<static...>
// with exactly one placeholder, and returns the placeholder name and the collection.
func singleIDPath(path string) (name, collection string, ok bool) {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segs) < 3 || segs[0] != "v1" {
		return "", "", false
	}
	if strings.Count(path, "{") != 1 {
		return "", "", false
	}
	for i := 2; i < len(segs); i++ {
		seg := segs[i]
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			return strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}"), strings.Join(segs[1:i], "/"), true
		}
	}
	return "", "", false
}

// singleIDNote explains why singleIDPath rejected a path that contains a placeholder.
func singleIDNote(path string) string {
	if strings.Count(path, "{") > 1 {
		return "path has more than one parameter; id source not obvious"
	}
	return "path has no /v1/<collection>/{id} placeholder; id source not obvious"
}

// itemIDs extracts result.items[].id from a page envelope.
func itemIDs(decoded any) ([]string, bool) {
	result, ok := resultObject(decoded)
	if !ok {
		return nil, false
	}
	raw, ok := result["items"].([]any)
	if !ok {
		return nil, false
	}
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := obj["id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids, true
}

// nextCursor returns result.nextCursor, or "" when absent.
func nextCursor(decoded any) string {
	result, ok := resultObject(decoded)
	if !ok {
		return ""
	}
	c, _ := result["nextCursor"].(string)
	return c
}

func resultObject(decoded any) (map[string]any, bool) {
	env, ok := decoded.(map[string]any)
	if !ok {
		return nil, false
	}
	result, ok := env["result"].(map[string]any)
	return result, ok
}
