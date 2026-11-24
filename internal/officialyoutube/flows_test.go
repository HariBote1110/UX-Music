package officialyoutube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/playlistservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func officialClient(t *testing.T) *http.Client {
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		t.Helper()
		body := ""
		switch r.URL.Host + r.URL.Path {
		case "www.youtube.com/oembed":
			body = `{"title":"Official title","author_name":"Official author","thumbnail_url":"https://i.ytimg.com/vi/dQw4w9WgXcQ/default.jpg"}`
		case "www.googleapis.com/youtube/v3/videos":
			if r.URL.Query().Get("key") == "" {
				t.Error("missing key")
			}
			body = `{"items":[{"snippet":{"title":"API title","description":"Official description","channelTitle":"API author"},"contentDetails":{"duration":"PT3M12S"}}]}`
		case "www.googleapis.com/youtube/v3/captions":
			body = `{"items":[{"id":"cap_ja","snippet":{"language":"ja","name":"Japanese","trackKind":"standard"}},{"id":"cap_en","snippet":{"language":"en","name":"English","trackKind":"ASR"}}]}`
		default:
			t.Errorf("unexpected endpoint: %s", r.URL)
			return nil, apicore.InvalidRequest()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
}
func withJobs(t *testing.T, s *Service) *jobs.Service {
	t.Helper()
	_, e := s.options.Repository.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: raw(api.LocalIdentity{DeviceId: "dev_host"})}}})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(s.options.Repository, nil)
	if e != nil {
		t.Fatal(e)
	}
	s.options.Jobs = j
	t.Cleanup(j.Close)
	return j
}
func await(t *testing.T, j *jobs.Service, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		v, e := j.Get(context.Background(), apicore.LocalPrincipal(), id)
		if e != nil {
			t.Fatal(e)
		}
		if v.Status != "queued" && v.Status != "running" {
			valid(t, "Job", v)
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job timeout")
	return api.Job{}
}
func jobItems(t *testing.T, s *Service, id string) []api.JobItem {
	t.Helper()
	snap, e := s.options.Repository.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	rows, _ := snap.List(storage.JobItems, repository.ListOptions{Limit: 1000})
	out := []api.JobItem{}
	for _, row := range rows {
		if strings.HasPrefix(row.ID, id+"/") {
			page := decode[api.JobItemPage](string(row.Value))
			valid(t, "JobItemPage", page)
			out = append(out, page.Items...)
		}
	}
	return out
}
func TestResolveOfficialOnly(t *testing.T) {
	for _, key := range []string{"", "configured"} {
		t.Run(key, func(t *testing.T) {
			s := setup(t)
			j := withJobs(t, s)
			s.options.Provider = &HTTPProvider{Client: officialClient(t), APIKey: func() string { return key }}
			q := api.ResolveYouTubeRequest{Body: api.YouTubeResolve{Url: "https://youtu.be/dQw4w9WgXcQ", CaptionPreference: ptr([]string{"en"})}}
			accepted, e := s.ResolveYouTube(context.Background(), caller("resolve"), q)
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "Job", accepted)
			done := await(t, j, accepted.JobId)
			if done.Status != "succeeded" {
				t.Fatal(done.Error)
			}
			m, e := done.Result.AsYouTubeResolutionResult()
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "YouTubeResolutionResult", m)
			if m.Author == nil || m.Title == "" || m.ContentLoudness.Status != "unavailable" {
				t.Fatal(m)
			}
			if key == "" {
				if m.DurationSeconds != nil || m.Description != nil || m.CaptionTracks != nil || len(*m.UnavailableFields) != 5 {
					t.Fatal(m)
				}
			} else {
				if m.DurationSeconds == nil || *m.DurationSeconds != 3*60+12 || m.Description == nil || (*m.CaptionTracks)[0].LanguageCode != "en" {
					t.Fatal(m)
				}
			}
			if len(jobItems(t, s, done.JobId)) != 1 {
				t.Fatal("missing resolution item")
			}
			again, e := s.ResolveYouTube(context.Background(), caller("resolve"), q)
			if e != nil || again.JobId != done.JobId {
				t.Fatal(again, e)
			}
			track, e := s.RegisterYouTube(context.Background(), caller("register"), api.RegisterYouTubeRequest{Body: api.YouTubeRegistration{ResolutionJobId: &done.JobId}})
			if e != nil || track.Title != m.Title {
				t.Fatal(track, e)
			}
			valid(t, "Track", track)
		})
	}
}

type fakeProvider struct {
	list PlaylistMetadata
	err  error
}

func (f fakeProvider) Video(context.Context, string) (api.YouTubeResolutionResult, error) {
	return api.YouTubeResolutionResult{}, apicore.CapabilityUnavailable()
}
func (f fakeProvider) Playlist(context.Context, string) (PlaylistMetadata, error) {
	return f.list, f.err
}
func count(t *testing.T, s *Service, col string) int {
	snap, e := s.options.Repository.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	rows, _ := snap.List(col, repository.ListOptions{Limit: 1000})
	return len(rows)
}
func TestPlaylistImport(t *testing.T) {
	t.Run("no access", func(t *testing.T) {
		s := setup(t)
		j := withJobs(t, s)
		s.options.Provider = &HTTPProvider{}
		accepted, e := s.ImportYouTubePlaylist(context.Background(), caller("import"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "Job", accepted)
		done := await(t, j, accepted.JobId)
		if done.Status != "failed" || done.Error == nil || done.Error.Code != "capability_unavailable" {
			t.Fatal(done)
		}
		if count(t, s, storage.Tracks)+count(t, s, storage.Playlists)+count(t, s, storage.PlaylistEntries) != 0 {
			t.Fatal("created entities")
		}
	})
	t.Run("official access", func(t *testing.T) {
		s := setup(t)
		j := withJobs(t, s)
		s.options.Playlists = playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
		s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official playlist", Items: []PlaylistVideo{{VideoID: "dQw4w9WgXcQ"}, {VideoID: "abcdefghijk"}, {VideoID: "abcdefghijk"}, {VideoID: "zzzzzzzzzzz", SkipReason: "private"}, {SkipReason: "unavailable"}}}}
		_, e := s.RegisterYouTube(context.Background(), caller("existing"), decode[api.RegisterYouTubeRequest](`{"body":{"videoId":"dQw4w9WgXcQ"}}`))
		if e != nil {
			t.Fatal(e)
		}
		accepted, e := s.ImportYouTubePlaylist(context.Background(), caller("import"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
		if e != nil {
			t.Fatal(e)
		}
		done := await(t, j, accepted.JobId)
		if done.Result == nil {
			t.Fatal(done.Error)
		}
		r, e := done.Result.AsYouTubePlaylistImportResult()
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "YouTubePlaylistImportResult", r)
		if r.ImportedCount != 1 || r.UpdatedCount != 1 || r.SkippedCount != 3 {
			t.Fatalf("counts: %+v", r)
		}
		if count(t, s, storage.Tracks) != 2 || count(t, s, storage.Playlists) != 1 || count(t, s, storage.PlaylistEntries) != 2 {
			t.Fatal("incorrect stored entities")
		}
		for _, item := range jobItems(t, s, done.JobId) {
			valid(t, "JobItem", item)
			v, e := item.Result.AsYouTubeImportItemResult()
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "YouTubeImportItemResult", v)
		}
	})
}

type fakePlayback struct {
	begins, ends, reports int
	clock                 func() time.Time
}

func (f *fakePlayback) Begin(_ context.Context, _ application.Caller, q api.EmbedSessionCreate) (api.EmbedSessionDescriptor, string, error) {
	f.begins++
	return api.EmbedSessionDescriptor{SessionId: fmt.Sprintf("embed_%d", f.begins), OfficialVideoId: q.VideoId, OriginPolicy: "officialOnly", DocumentUrl: "http://127.0.0.1:1234/embed/document_token", EngineInstanceId: "engine", AuthorityEpoch: "7", DeviceSequence: "1", ExpiresAt: f.clock().Add(time.Hour)}, "7", nil
}
func (f *fakePlayback) End(context.Context, application.Caller, api.EmbedSessionDescriptor) error {
	f.ends++
	return nil
}
func (f *fakePlayback) Report(_ context.Context, _ application.Caller, _ api.EmbedSessionDescriptor, r api.EmbedEngineReport) (api.ReportAck, error) {
	f.reports++
	return api.ReportAck{Kind: "onlineAck", AcceptedThrough: r.Report.DeviceSequence, DirectiveWatermark: "0", ObservationReceipts: []api.ObservationReceipt{}}, nil
}
func TestEmbedSession(t *testing.T) {
	s := setup(t)
	f := &fakePlayback{clock: s.options.Clock}
	s.options.Playback = f
	ctx := context.Background()
	q := decode[api.BeginEmbedSessionRequest](`{"body":{"videoId":"dQw4w9WgXcQ","playbackSessionId":"playback"}}`)
	d, e := s.BeginEmbedSession(ctx, caller("begin"), q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "EmbedSessionDescriptor", d)
	again, e := s.BeginEmbedSession(ctx, caller("begin"), q)
	if e != nil || again.SessionId != d.SessionId || f.begins != 1 {
		t.Fatal(again, e)
	}
	report := decode[api.ReportEmbedEngineRequest](fmt.Sprintf(`{"path":{"id":%q},"body":{"sessionId":%q,"state":"active","report":{"kind":"started","engineInstanceId":"engine","authorityEpoch":"7","deviceSequence":"1"}}}`, d.SessionId, d.SessionId))
	ack, e := s.ReportEmbedEngine(ctx, caller("report"), report)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "ReportAck", ack)
	if _, e = s.ReportEmbedEngine(ctx, caller("duplicate"), report); e == nil {
		t.Fatal("duplicate accepted")
	}
	report.Body.Report.DeviceSequence = "2"
	report.Body.Report.AuthorityEpoch = "6"
	if _, e = s.ReportEmbedEngine(ctx, caller("stale"), report); e == nil {
		t.Fatal("stale accepted")
	}
	report.Body.Report.AuthorityEpoch = "7"
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.ReportEmbedEngine(ctx, caller("concurrent"), report) }()
	}
	wg.Wait()
	end := api.EndEmbedSessionRequest{Path: api.EndEmbedSessionPath{Id: d.SessionId}, Body: api.EmbedSessionIdRequest{Id: d.SessionId}}
	for i := 0; i < 2; i++ {
		v, e := s.EndEmbedSession(ctx, caller("end"), end)
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "MutationReceipt", v)
	}
	if f.ends != 1 || f.reports != 2 {
		t.Fatal(f)
	}
	report.Body.Report.DeviceSequence = "3"
	if _, e = s.ReportEmbedEngine(ctx, caller("after-end"), report); e == nil {
		t.Fatal("closed accepted")
	}
	c := caller("device")
	c.Principal = apicore.DevicePrincipal("dev_other", nil)
	if _, e = s.BeginEmbedSession(ctx, c, q); e == nil {
		t.Fatal("remote accepted")
	}
}

// rejectingPlayback returns descriptors that BeginEmbedSession must reject.
type rejectingPlayback struct {
	fakePlayback
	mutate func(*api.EmbedSessionDescriptor)
}

func (f *rejectingPlayback) Begin(ctx context.Context, c application.Caller, q api.EmbedSessionCreate) (api.EmbedSessionDescriptor, string, error) {
	d, epoch, e := f.fakePlayback.Begin(ctx, c, q)
	if e == nil && f.mutate != nil {
		f.mutate(&d)
	}
	return d, epoch, e
}

func TestEmbedBeginRejectionEndsBackendSession(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*api.EmbedSessionDescriptor)
	}{
		{"epoch mismatch", func(d *api.EmbedSessionDescriptor) { d.AuthorityEpoch = "9" }},
		{"wrong video", func(d *api.EmbedSessionDescriptor) { d.OfficialVideoId = "oHg5SJYRHA0" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t)
			f := &rejectingPlayback{fakePlayback: fakePlayback{clock: s.options.Clock}, mutate: tc.mutate}
			s.options.Playback = f
			q := decode[api.BeginEmbedSessionRequest](`{"body":{"videoId":"dQw4w9WgXcQ","playbackSessionId":"playback"}}`)
			if _, e := s.BeginEmbedSession(context.Background(), caller("begin"), q); e == nil {
				t.Fatal("invalid descriptor accepted")
			}
			if f.ends != 1 {
				t.Fatalf("ends=%d, want 1 (orphaned backend session)", f.ends)
			}
			if len(s.sessions) != 0 {
				t.Fatal("rejected session stored")
			}
		})
	}
}

// failFirstStartJobs simulates a Jobs.Start failure after the acceptance
// commit has already persisted the job and its receipt.
type failFirstStartJobs struct {
	*jobs.Service
	failed bool
}

func (j *failFirstStartJobs) Start(id string, r jobs.Runner) error {
	if !j.failed {
		j.failed = true
		return errors.New("injected start failure")
	}
	return j.Service.Start(id, r)
}

func TestResolveReplayStartsStrandedJob(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	s.options.Jobs = &failFirstStartJobs{Service: j}
	s.options.Provider = &HTTPProvider{Client: officialClient(t), APIKey: func() string { return "" }}
	q := api.ResolveYouTubeRequest{Body: api.YouTubeResolve{Url: "https://youtu.be/dQw4w9WgXcQ"}}
	accepted, e := s.ResolveYouTube(context.Background(), caller("resolve"), q)
	if e == nil {
		t.Fatal("first attempt should report the start failure")
	}
	// The retry takes the receipt branch; it must start the stranded job
	// instead of returning it queued forever.
	replay, e := s.ResolveYouTube(context.Background(), caller("resolve"), q)
	if e != nil {
		t.Fatal(e)
	}
	if replay.JobId != accepted.JobId {
		t.Fatalf("replay job %s, want %s", replay.JobId, accepted.JobId)
	}
	if done := await(t, j, accepted.JobId); done.Status != "succeeded" {
		t.Fatalf("status %s, error %+v", done.Status, done.Error)
	}
}

func TestProviderFallsBackToDataAPIWhenOEmbedRefuses(t *testing.T) {
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		body := ""
		status := 200
		switch r.URL.Host + r.URL.Path {
		case "www.youtube.com/oembed":
			// Embedding disabled: oEmbed refuses, the Data API still resolves.
			status = 403
		case "www.googleapis.com/youtube/v3/videos":
			body = `{"items":[{"snippet":{"title":"API title","description":"Official description","channelTitle":"API author"},"contentDetails":{"duration":"PT1M2S"}}]}`
		case "www.googleapis.com/youtube/v3/captions":
			body = `{"items":[{"id":"cap_asr","snippet":{"language":"en","name":"English","trackKind":"asr"}}]}`
		default:
			return nil, apicore.InvalidRequest()
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	p := &HTTPProvider{Client: client, APIKey: func() string { return "configured" }}
	r, e := p.Video(context.Background(), "dQw4w9WgXcQ")
	if e != nil {
		t.Fatal(e)
	}
	if r.Title != "API title" {
		t.Fatalf("title %q", r.Title)
	}
	if r.CaptionTracks == nil || len(*r.CaptionTracks) != 1 || (*r.CaptionTracks)[0].Kind != api.YouTubeCaptionTrackKind("automatic") {
		t.Fatalf("caption tracks %+v", r.CaptionTracks)
	}
}

func TestImportMissingTargetCreatesNothing(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	s.options.Playlists = playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
	s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official", Items: []PlaylistVideo{{VideoID: "abcdefghijk"}}}}
	q := decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123","playlistId":"missing"}}`)
	accepted, err := s.ImportYouTubePlaylist(context.Background(), caller("missing-target"), q)
	if err != nil {
		t.Fatal(err)
	}
	done := await(t, j, accepted.JobId)
	if done.Status != "failed" || done.Error == nil || done.Error.Code != "not_found" {
		t.Fatal(done)
	}
	if count(t, s, storage.Tracks) != 0 {
		t.Fatal("missing target left registered tracks")
	}
}

func TestImportResultPageReference(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	s.options.Playlists = playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
	s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official", Items: []PlaylistVideo{{VideoID: "abcdefghijk"}}}}
	accepted, err := s.ImportYouTubePlaylist(context.Background(), caller("reference"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
	if err != nil {
		t.Fatal(err)
	}
	done := await(t, j, accepted.JobId)
	if done.Result == nil {
		t.Fatal(done.Error)
	}
	result, err := done.Result.AsYouTubePlaylistImportResult()
	if err != nil {
		t.Fatal(err)
	}
	ref := result.ItemsPageRef
	page, err := j.ListJobItems(context.Background(), apicore.LocalPrincipal(), done.JobId, api.JobItemQuery{Cursor: &ref.Cursor, SnapshotRevision: &ref.SnapshotRevision})
	if err != nil {
		t.Fatal(err)
	}
	valid(t, "JobItemPage", page)
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
}

type interceptRepository struct {
	repository.Repository
	before func(repository.CommitRequest)
}

func (r interceptRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.before(q)
	return r.Repository.Commit(ctx, q)
}

func TestImportCancellationBeforeBatchCommit(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	s.options.Playlists = playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
	s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official", Items: []PlaylistVideo{{VideoID: "abcdefghijk"}}}}
	base := s.options.Repository
	s.options.Repository = interceptRepository{Repository: base, before: func(q repository.CommitRequest) {
		if len(q.Jobs) == 0 {
			return
		}
		for _, entity := range q.Entities {
			if entity.Collection == storage.Tracks {
				if _, err := j.Cancel(context.Background(), apicore.LocalPrincipal(), q.Jobs[0].ID); err != nil {
					t.Error(err)
				}
				return
			}
		}
	}}
	accepted, err := s.ImportYouTubePlaylist(context.Background(), caller("cancel-batch"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
	if err != nil {
		t.Fatal(err)
	}
	done := await(t, j, accepted.JobId)
	if done.Status != "cancelled" {
		t.Fatal(done)
	}
	if count(t, s, storage.Tracks) != 0 || count(t, s, storage.JobItems) != 0 || count(t, s, storage.Playlists) != 0 {
		t.Fatal("cancelled batch committed entities")
	}
}

func TestImportBatchBoundary(t *testing.T) {
	s := setup(t)
	j := withJobs(t, s)
	s.options.Playlists = playlistservice.New(playlistservice.Options{Repository: s.options.Repository, Clock: s.options.Clock})
	videos := make([]PlaylistVideo, 201)
	for i := range videos {
		videos[i].VideoID = fmt.Sprintf("%011d", i)
	}
	s.options.Provider = fakeProvider{list: PlaylistMetadata{Title: "Official", Items: videos}}
	base := s.options.Repository
	s.options.Repository = interceptRepository{Repository: base, before: func(q repository.CommitRequest) {
		tracks := 0
		for _, entity := range q.Entities {
			if entity.Collection == storage.Tracks {
				tracks++
			}
		}
		if tracks == 0 {
			return
		}
		if tracks > 200 || len(q.Jobs) != 1 || len(q.Receipts) != 1 || len(q.ChangeLog) != len(q.Entities) {
			t.Errorf("non-atomic or oversized batch: %+v", q)
		}
	}}
	accepted, err := s.ImportYouTubePlaylist(context.Background(), caller("batch-boundary"), decode[api.ImportYouTubePlaylistRequest](`{"body":{"url":"https://youtube.com/playlist?list=PL1234567890123"}}`))
	if err != nil {
		t.Fatal(err)
	}
	done := await(t, j, accepted.JobId)
	if done.Status != "succeeded" {
		t.Fatal(done.Error)
	}
	result, err := done.Result.AsYouTubePlaylistImportResult()
	if err != nil {
		t.Fatal(err)
	}
	valid(t, "YouTubePlaylistImportResult", result)
	if result.ImportedCount != len(videos) || count(t, s, storage.Tracks) != len(videos) || count(t, s, storage.PlaylistEntries) != len(videos) || count(t, s, storage.JobItems) != 2 {
		t.Fatal(result)
	}
	for _, item := range jobItems(t, s, done.JobId) {
		if item.Status != "succeeded" {
			t.Fatal(item)
		}
	}
}

func TestOfficialProviderRejectsRedirect(t *testing.T) {
	calls := 0
	p := &HTTPProvider{Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://other.test/metadata"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"title":"Redirected"}`))}, nil
	})}}
	if _, err := p.Video(context.Background(), "dQw4w9WgXcQ"); err == nil {
		t.Fatal("redirect accepted")
	}
	if calls != 1 {
		t.Fatalf("followed redirect: %d requests", calls)
	}
}

func TestYouTubeThumbnails(t *testing.T) {
	for _, key := range []string{"", "key"} {
		t.Run(key, func(t *testing.T) {
			provider := &HTTPProvider{APIKey: func() string { return key }, Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				body := `{"title":"Title","author_name":"Author","thumbnail_url":"https://i.ytimg.com/image.jpg","thumbnail_width":120,"thumbnail_height":90}`
				if r.URL.Path == "/youtube/v3/videos" {
					thumbnails := map[string]api.YouTubeThumbnail{}
					for i := 0; i < 10; i++ {
						name := fmt.Sprintf("size%d", i)
						thumbnails[name] = api.YouTubeThumbnail{Url: "https://i.ytimg.com/" + name + ".jpg", Width: 120 + i, Height: 90 + i}
					}
					thumbnails["bad"] = api.YouTubeThumbnail{Url: "http://i.ytimg.com/bad.jpg", Width: 120, Height: 90}
					thumbnails["empty"] = api.YouTubeThumbnail{Url: "https://i.ytimg.com/empty.jpg"}
					body = string(raw(map[string]any{"items": []any{map[string]any{"snippet": map[string]any{"title": "Title", "thumbnails": thumbnails}}}}))
				}
				if r.URL.Path == "/youtube/v3/captions" {
					body = `{"items":[]}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
			})}}
			v, e := provider.Video(context.Background(), "dQw4w9WgXcQ")
			if e != nil {
				t.Fatal(e)
			}
			s := setup(t)
			j := withJobs(t, s)
			s.options.Provider = provider
			accepted, e := s.ResolveYouTube(context.Background(), caller("thumbnails"), api.ResolveYouTubeRequest{Body: api.YouTubeResolve{Url: "https://youtu.be/dQw4w9WgXcQ"}})
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "Job", accepted)
			done := await(t, j, accepted.JobId)
			if done.Status != "succeeded" {
				t.Fatal("resolution failed")
			}
			v, e = done.Result.AsYouTubeResolutionResult()
			if e != nil {
				t.Fatal(e)
			}
			if key != "" && len(*v.Thumbnails) != min(1+10, 8) {
				t.Fatal("thumbnail limit")
			}
			if e = s.validate("YouTubeResolutionResult", v); e != nil {
				t.Fatal(e)
			}
			if v.Thumbnails == nil || len(*v.Thumbnails) == 0 || len(*v.Thumbnails) > 8 {
				t.Fatal("missing thumbnails")
			}
			for _, thumbnail := range *v.Thumbnails {
				if !strings.HasPrefix(thumbnail.Url, "https://") || thumbnail.Width <= 0 || thumbnail.Height <= 0 {
					t.Fatal(thumbnail)
				}
			}
			if v.Artwork != nil {
				t.Fatal("thumbnail imported as artwork")
			}
		})
	}
}
