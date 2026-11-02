package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
)

var background = context.Background()

func broker(t *testing.T, opts Options) *Broker {
	t.Helper()
	b, err := NewBroker(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}
func device(id string, scopes ...string) apicore.Principal {
	s := apicore.ScopeSet{}
	for _, v := range scopes {
		s[v] = struct{}{}
	}
	return apicore.DevicePrincipal(id, s)
}
func subscribe(t *testing.T, b *Broker, r SubscribeRequest) *Subscription {
	t.Helper()
	s, err := b.Subscribe(background, r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
func request() SubscribeRequest {
	return SubscribeRequest{Principal: apicore.LocalPrincipal(), Topics: []string{"library", "jobs", "engine"}, EngineInstanceID: "engine-a"}
}
func library() Envelope {
	var p apitypes.EventPayload
	_ = p.FromLibraryChanged(apitypes.LibraryChanged{Kind: "library.changed", LibraryRevision: "9007199254740993", CommitId: "commit-a"})
	topic := "library"
	rev := "9007199254740993"
	return Envelope{EventEnvelope: apitypes.EventEnvelope{Topic: &topic, Lane: "invalidation", Kind: "library.changed", Revision: &rev, Payload: p}, ResourceID: "library"}
}
func progress(n int) Envelope {
	var p apitypes.EventPayload
	_ = p.UnmarshalJSON([]byte(fmt.Sprintf(`{"kind":"jobs.progress","progress":{"kind":"metadataUpdateProgress","jobId":"job-a","stage":"writing","itemsDone":%d,"currentItemId":"track-a"}}`, n)))
	topic := "jobs"
	return Envelope{EventEnvelope: apitypes.EventEnvelope{Topic: &topic, Lane: "progress", Kind: "jobs.progress", Payload: p}, ResourceID: "job-a", RequiredScope: "library.write", OwnerDeviceID: "dev_a"}
}
func directive(id string) Envelope {
	var p apitypes.EventPayload
	_ = p.UnmarshalJSON([]byte(fmt.Sprintf(`{"kind":"engine.directive","directiveId":%q,"sessionId":"session-a","authorityDeviceId":"dev_host","targetDeviceId":"dev_a","engineInstanceId":"engine-a","authorityEpoch":"1","directiveSequence":"9007199254740993","action":{"kind":"pause"}}`, id)))
	topic := "engine"
	return Envelope{EventEnvelope: apitypes.EventEnvelope{Topic: &topic, Lane: "directive", Kind: "engine.directive", Payload: p}, ResourceID: "session-a"}
}
func publish(t *testing.T, b *Broker, e Envelope) {
	t.Helper()
	if err := b.Publish(background, e); err != nil {
		t.Fatal(err)
	}
}
func next(t *testing.T, s *Subscription) Frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(background, time.Second)
	defer cancel()
	f, err := s.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f.Envelope != nil {
		validate(t, *f.Envelope)
	}
	return f
}

var testSchemaOnce sync.Once
var eventSchema *openapi3.Schema
var schemaErr error

func validate(t *testing.T, e apitypes.EventEnvelope) {
	t.Helper()
	testSchemaOnce.Do(func() {
		var doc *openapi3.T
		doc, schemaErr = openapi3.NewLoader().LoadFromData(registry.Spec)
		if schemaErr == nil {
			eventSchema = doc.Components.Schemas["EventEnvelope"].Value
		}
	})
	if schemaErr != nil {
		t.Fatal(schemaErr)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if err = eventSchema.VisitJSON(v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
}
func TestLaneIsolation(t *testing.T) {
	b := broker(t, Options{})
	s := subscribe(t, b, request())
	for i := 0; i < 2000; i++ {
		publish(t, b, progress(i))
	}
	publish(t, b, library())
	publish(t, b, directive("d-a"))
	seen := map[string]int{}
	for i := 0; i < 3; i++ {
		f := next(t, s)
		if f.Error != nil {
			t.Fatal(f.Error)
		}
		seen[string(f.Envelope.Lane)]++
		if f.Envelope.Lane == "progress" {
			raw, _ := f.Envelope.Payload.MarshalJSON()
			var p struct {
				Progress struct {
					ItemsDone int `json:"itemsDone"`
				} `json:"progress"`
			}
			_ = json.Unmarshal(raw, &p)
			if p.Progress.ItemsDone != 1999 {
				t.Fatal(p)
			}
		}
	}
	for _, l := range []string{"progress", "invalidation", "directive"} {
		if seen[l] != 1 {
			t.Fatal(seen)
		}
	}
}
func TestOverflowRecovery(t *testing.T) {
	for _, lane := range []string{"invalidation", "directive"} {
		t.Run(lane, func(t *testing.T) {
			b := broker(t, Options{InvalidationCapacity: 2, DirectiveCapacity: 2})
			s := subscribe(t, b, request())
			done := make(chan struct{})
			go func() {
				defer close(done)
				for i := 0; i < 100; i++ {
					var e Envelope
					if lane == "directive" {
						e = directive(fmt.Sprint(i))
					} else {
						e = library()
					}
					if err := b.Publish(background, e); err != nil {
						return
					}
				}
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("publish blocked")
			}
			f := next(t, s)
			if f.Error == nil || f.Error.Code != "resync_required" {
				t.Fatalf("%+v", f)
			}
			if _, err := s.Next(background); err == nil {
				t.Fatal("subscription still open")
			}
			healthy := subscribe(t, b, request())
			if lane == "invalidation" {
				publish(t, b, library())
				if next(t, healthy).Envelope == nil {
					t.Fatal("healthy subscriber lost")
				}
			}
		})
	}
}

type ackStore struct {
	fail bool
	ids  []string
}

func (s *ackStore) Ack(_ context.Context, p apicore.Principal, d apitypes.PlaybackDirective) error {
	if s.fail {
		return errors.New("ack failed")
	}
	s.ids = append(s.ids, d.DirectiveId)
	return nil
}
func TestDirectiveOutbox(t *testing.T) {
	store := &ackStore{}
	b := broker(t, Options{AckStore: store})
	publish(t, b, directive("d-a"))
	if got := b.PendingDirectives("session-a"); len(got) != 1 {
		t.Fatal(got)
	}
	r := SubscribeRequest{Principal: device("dev_a", "receiver.report"), Topics: []string{"engine"}, EngineInstanceID: "engine-a"}
	s := subscribe(t, b, r)
	if next(t, s).Envelope.Kind != "engine.directive" {
		t.Fatal("no recovery")
	}
	s.Close()
	s = subscribe(t, b, r)
	_ = next(t, s)
	if err := b.Ack(background, device("dev_b", "receiver.report"), "d-a"); err == nil {
		t.Fatal("foreign ack")
	}
	store.fail = true
	if err := b.Ack(background, r.Principal, "d-a"); err == nil || len(b.PendingDirectives("session-a")) != 1 {
		t.Fatal("failed ack lost directive")
	}
	store.fail = false
	if err := b.Ack(background, r.Principal, "d-a"); err != nil {
		t.Fatal(err)
	}
	if len(store.ids) != 1 || len(b.PendingDirectives("session-a")) != 0 {
		t.Fatal("ack not removed")
	}
	if len(broker(t, Options{}).PendingDirectives("session-a")) != 0 {
		t.Fatal("restart restored outbox")
	}
}
func TestCursorBindingsAndDecimals(t *testing.T) {
	b := broker(t, Options{})
	b.sequence = 9007199254740992
	r := request()
	s := subscribe(t, b, r)
	publish(t, b, library())
	e := next(t, s).Envelope
	if e.Sequence != "9007199254740993" || *e.Revision != "9007199254740993" {
		t.Fatal(e)
	}
	r.After = *e.Cursor
	if _, err := b.Subscribe(background, r); err != nil {
		t.Fatal(err)
	}
	cases := []SubscribeRequest{r, r, r}
	cases[0].Principal = device("other", "library.read", "receiver.report", "library.write")
	cases[1].Topics = []string{"library"}
	cases[2].After = r.After[:len(r.After)/2] + "AA"
	for i, c := range cases {
		if _, err := b.Subscribe(background, c); err == nil {
			t.Fatalf("accepted binding %d", i)
		}
	}
	if _, err := broker(t, Options{}).Subscribe(background, r); err == nil {
		t.Fatal("accepted foreign epoch")
	}
	publish(t, b, library())
	s2 := subscribe(t, b, r)
	if next(t, s2).Envelope.Sequence != "9007199254740994" {
		t.Fatal("missing replay")
	}
	for _, bad := range []string{"01", "18446744073709551616", "-1"} {
		e := library()
		e.Revision = &bad
		if b.Publish(background, e) == nil {
			t.Fatalf("accepted revision %s", bad)
		}
	}
}
func TestPermissions(t *testing.T) {
	b := broker(t, Options{})
	if _, err := b.Subscribe(background, SubscribeRequest{Principal: device("d"), Topics: []string{"library"}}); err == nil {
		t.Fatal("library permission bypass")
	}
	r := SubscribeRequest{Principal: device("dev_b", "receiver.report"), Topics: []string{"engine"}, EngineInstanceID: "engine-a"}
	s := subscribe(t, b, r)
	publish(t, b, directive("d-a"))
	ctx, cancel := context.WithTimeout(background, 10*time.Millisecond)
	defer cancel()
	if _, err := s.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	doc, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	features := map[string]bool{"local": true}
	for _, v := range doc.Components.Schemas["FeatureScope"].Value.Enum {
		features[v.(string)] = true
	}
	for topic, scope := range topicScopes {
		if !features[scope] {
			t.Fatalf("%s: %s outside contract", topic, scope)
		}
	}
}
func TestRepositoryDurability(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b := broker(t, Options{})
	if err = b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	s := subscribe(t, b, request())
	if err = b.Enqueue(background, "1", library()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(background, 10*time.Millisecond)
	defer cancel()
	if _, err = s.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("released before commit", err)
	}
	if _, err = repo.Commit(background, repository.CommitRequest{ExpectedRevision: "0"}); err != nil {
		t.Fatal(err)
	}
	_ = next(t, s)
	if err = b.Enqueue(background, "1", library()); err != nil {
		t.Fatal(err)
	}
	_ = next(t, s)
}

func TestReplayAndRevocation(t *testing.T) {
	b := broker(t, Options{ReplayCapacity: 2})
	r := SubscribeRequest{Principal: device("dev_a", "receiver.report"), Topics: []string{"engine"}, EngineInstanceID: "engine-a"}
	s := subscribe(t, b, r)
	r.After = s.Cursor()
	publish(t, b, directive("d-a"))
	_ = next(t, s)
	b.options.AckStore = &ackStore{}
	if err := b.Ack(background, r.Principal, "d-a"); err != nil {
		t.Fatal(err)
	}
	recovered := subscribe(t, b, r)
	ctx, cancel := context.WithTimeout(background, 10*time.Millisecond)
	defer cancel()
	if _, err := recovered.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("replayed acknowledged directive", err)
	}
	publish(t, b, directive("d-b"))
	if len(b.PendingDirectives("session-a")) != 1 {
		t.Fatal("missing pending")
	}
	restarted := broker(t, Options{})
	if len(restarted.PendingDirectives("session-a")) != 0 {
		t.Fatal("restart retained pending")
	}
	b.Revoke("dev_a")
	if next(t, s).Error == nil {
		t.Fatal("revoked subscriber remains active")
	}
	lib := request()
	lib.Topics = []string{"library"}
	start := subscribe(t, b, lib)
	lib.After = start.Cursor()
	for i := 0; i < 3; i++ {
		publish(t, b, library())
	}
	if _, err := b.Subscribe(background, lib); err == nil {
		t.Fatal("expired replay accepted")
	}
}

func TestJobAndEnginePermissions(t *testing.T) {
	b := broker(t, Options{})
	for _, tc := range []struct {
		name, owner, scope, engine string
		want                       bool
	}{
		{"owner", "dev_a", "library.write", "engine-a", true},
		{"foreign", "dev_b", "library.write", "engine-a", false},
		{"wrong scope", "dev_a", "library.read", "engine-a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := SubscribeRequest{Principal: device(tc.owner, tc.scope), Topics: []string{"jobs"}}
			s := subscribe(t, b, r)
			publish(t, b, progress(1))
			ctx, cancel := context.WithTimeout(background, 10*time.Millisecond)
			defer cancel()
			f, err := s.Next(ctx)
			if tc.want {
				if err != nil || f.Envelope == nil {
					t.Fatal(f, err)
				}
				validate(t, *f.Envelope)
			} else if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
	r := SubscribeRequest{Principal: device("dev_a", "receiver.report"), Topics: []string{"engine"}, EngineInstanceID: "engine-b"}
	s := subscribe(t, b, r)
	publish(t, b, directive("d-engine"))
	ctx, cancel := context.WithTimeout(background, 10*time.Millisecond)
	defer cancel()
	if _, err := s.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("foreign engine received directive", err)
	}
}

func TestConcurrentPublishAndCancellation(t *testing.T) {
	b := broker(t, Options{InvalidationCapacity: 1024})
	ctx, cancel := context.WithCancel(background)
	defer cancel()
	s, err := b.Subscribe(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := b.Publish(background, library()); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	var previous uint64
	for i := 0; i < 80; i++ {
		f := next(t, s)
		n, err := decimal(f.Envelope.Sequence)
		if err != nil || n <= previous {
			t.Fatal("non-monotonic", n, err)
		}
		previous = n
	}
	wg.Wait()
	cancel()
	select {
	case <-s.Done():
	case <-time.After(time.Second):
		t.Fatal("context did not close subscription")
	}
}

func TestBindingsNormalisationAndExpiry(t *testing.T) {
	b := broker(t, Options{})
	r := request()
	r.Lanes = []Lane{Invalidation, Progress}
	s := subscribe(t, b, r)
	r.After = s.Cursor()
	r.Topics = []string{"engine", "library", "jobs", "library"}
	r.Lanes = []Lane{Progress, Invalidation, Progress}
	if _, err := b.Subscribe(background, r); err != nil {
		t.Fatal("set order affected binding", err)
	}
	r.Lanes = []Lane{Invalidation}
	if _, err := b.Subscribe(background, r); err == nil {
		t.Fatal("lane change accepted")
	}
	r = request()
	r.After = s.Cursor()
	r.Lanes = []Lane{Invalidation, Progress}
	r.Principal.CredentialGeneration = "new"
	if _, err := b.Subscribe(background, r); err == nil {
		t.Fatal("credential change accepted")
	}
	r = request()
	r.Lanes = []Lane{Invalidation, Progress}
	r.After = s.Cursor()
	r.Principal.Scopes["extra"] = struct{}{}
	if _, err := b.Subscribe(background, r); err == nil {
		t.Fatal("scope change accepted")
	}
	r = request()
	r.Lanes = []Lane{Invalidation, Progress}
	r.After = s.Cursor()
	b.options.ReplayLifetime = time.Nanosecond
	if _, err := b.Subscribe(background, r); err == nil {
		t.Fatal("expired cursor accepted")
	}
}

func TestProgressBoundAndEnvelopeOwnership(t *testing.T) {
	b := broker(t, Options{ProgressCapacity: 2})
	s := subscribe(t, b, request())
	for i := 0; i < 4; i++ {
		e := progress(i)
		e.ResourceID = fmt.Sprint(i)
		publish(t, b, e)
	}
	if len(s.progress) != 2 {
		t.Fatal("unbounded progress")
	}
	for i := 0; i < 2; i++ {
		_ = next(t, s)
	}
	e := library()
	publish(t, b, e)
	*e.Topic = "corrupt"
	*e.Revision = "01"
	f := next(t, s)
	if *f.Envelope.Topic != "library" {
		t.Fatal("producer mutated published event")
	}
	raw := library()
	raw.Lane = Progress
	if b.Publish(background, raw) == nil {
		t.Fatal("accepted incorrect lane")
	}
}

type ackFunc func(context.Context, apicore.Principal, apitypes.PlaybackDirective) error

func (f ackFunc) Ack(ctx context.Context, p apicore.Principal, d apitypes.PlaybackDirective) error {
	return f(ctx, p, d)
}
func TestAckRepositoryCallback(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b := broker(t, Options{AckStore: ackFunc(func(ctx context.Context, _ apicore.Principal, _ apitypes.PlaybackDirective) error {
		_, err := repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0"})
		return err
	})})
	if err = b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	publish(t, b, directive("first"))
	if err = b.Enqueue(background, "1", directive("after-ack")); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.Ack(background, device("dev_a", "receiver.report"), "first") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("ack repository callback deadlocked")
	}
	pending := b.PendingDirectives("session-a")
	if len(pending) != 1 || pending[0].DirectiveId != "after-ack" {
		t.Fatal(pending)
	}
}
func TestSlowSubscriberIsolation(t *testing.T) {
	b := broker(t, Options{InvalidationCapacity: 2})
	slow := subscribe(t, b, request())
	fast := subscribe(t, b, request())
	for i := 0; i < 5; i++ {
		publish(t, b, library())
		if f := next(t, fast); f.Envelope == nil {
			t.Fatal(f)
		}
	}
	if f := next(t, slow); f.Error == nil || f.Error.Code != "resync_required" {
		t.Fatal(f)
	}
}
func TestDeferredDeliveryError(t *testing.T) {
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b := broker(t, Options{})
	if err = b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	s := subscribe(t, b, request())
	if err = b.Enqueue(background, "1", directive("duplicate")); err != nil {
		t.Fatal(err)
	}
	publish(t, b, directive("duplicate"))
	_ = next(t, s)
	if _, err = repo.Commit(background, repository.CommitRequest{ExpectedRevision: "0"}); err != nil {
		t.Fatal(err)
	}
	if b.Err() == nil || len(b.pending) != 1 {
		t.Fatal("deferred failure discarded")
	}
	if f := next(t, s); f.Error == nil {
		t.Fatal("failure not visible to subscriber")
	}
}

func TestDirectiveReplayOrder(t *testing.T) {
	b := broker(t, Options{})
	publish(t, b, directive("old"))
	r := SubscribeRequest{Principal: device("dev_a", "receiver.report"), Topics: []string{"engine"}, EngineInstanceID: "engine-a"}
	s := subscribe(t, b, r)
	r.After = s.Cursor()
	s.Close()
	publish(t, b, directive("new"))
	recovered := subscribe(t, b, r)
	for _, want := range []string{"old", "new"} {
		d, err := next(t, recovered).Envelope.Payload.AsPlaybackDirective()
		if err != nil || d.DirectiveId != want {
			t.Fatalf("want %s: got %s, %v", want, d.DirectiveId, err)
		}
	}
}

func TestRequiredResourceID(t *testing.T) {
	for _, e := range []Envelope{library(), progress(1), directive("required-id")} {
		b := broker(t, Options{})
		e.ResourceID = ""
		if err := b.Publish(background, e); err == nil {
			t.Errorf("accepted empty resourceId for %s", e.Kind)
		}
	}
	b := broker(t, Options{})
	s := subscribe(t, b, request())
	publish(t, b, library())
	if got := next(t, s).Envelope.ResourceId; got != "library" {
		t.Fatalf("wire resourceId=%q", got)
	}
}

func TestSubscriptionLaneFilter(t *testing.T) {
	b := broker(t, Options{})
	r := request()
	r.Lanes = []Lane{Progress}
	s := subscribe(t, b, r)
	publish(t, b, library())
	publish(t, b, directive("filtered"))
	publish(t, b, progress(1))
	if f := next(t, s); f.Envelope.Lane != Progress {
		t.Fatal("lane filter ignored")
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if _, err := s.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	b.mu.Lock()
	buffered := len(s.invalidations) + len(s.directives) + len(s.progress)
	b.mu.Unlock()
	if buffered != 0 {
		t.Fatal("filtered lanes buffered")
	}
	r.After = s.Cursor()
	r.Lanes = []Lane{Invalidation}
	if _, err := b.Subscribe(background, r); err == nil {
		t.Fatal("cursor accepted different lanes")
	}
	r.Lanes = []Lane{Progress, Progress}
	resumed, err := b.Subscribe(background, r)
	if err != nil {
		t.Fatal(err)
	}
	resumed.Close()
	all := request()
	original := subscribe(t, b, all)
	all.After = original.Cursor()
	all.Lanes = []Lane{Directive, Progress, Invalidation}
	explicit, err := b.Subscribe(background, all)
	if err != nil {
		t.Fatal(err)
	}
	explicit.Close()
}

func TestGeneratedResourceID(t *testing.T) {
	b := broker(t, Options{})
	s := subscribe(t, b, request())
	e := library()
	e.ResourceID = ""
	e.ResourceId = "generated-library"
	publish(t, b, e)
	if got := next(t, s).Envelope.ResourceId; got != "generated-library" {
		t.Fatal(got)
	}
}

func TestWatermark(t *testing.T) {
	b := broker(t, Options{ReplayCapacity: 1})
	if got := b.Watermark(); got != "0" {
		t.Fatalf("initial watermark = %s", got)
	}
	for i := 1; i <= 3; i++ {
		publish(t, b, library())
		if got := b.Watermark(); got != fmt.Sprint(i) {
			t.Fatalf("watermark = %s, want %d", got, i)
		}
	}
	if err := b.Publish(background, Envelope{}); err == nil {
		t.Fatal("invalid event accepted")
	}
	if got := b.Watermark(); got != "3" {
		t.Fatalf("failed publish advanced watermark: %s", got)
	}
	b.Close()
	if got := b.Watermark(); got != "3" {
		t.Fatalf("close lost watermark: %s", got)
	}
}
