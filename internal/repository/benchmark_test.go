package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every fixture is shared by both engines; setup uses at most 1000 rows per
// durable commit, including the 1M-row append-only history.
type fixture struct {
	name                   string
	tracks, history, queue int
	batch                  int
}

var fixtures = []fixture{{name: "tracks10k", tracks: 10000, batch: 1}, {name: "tracks100k", tracks: 100000, batch: 1}, {name: "history1m", history: 1000000, batch: 1000}, {name: "batch200", tracks: 100000, batch: 200}, {name: "queue100k", queue: 100000, batch: 1}}

func trackValue(id int) []byte {
	return []byte(fmt.Sprintf(`{"id":"t%08d","title":"Synthetic Track","artist":"Fixture","padding":"%s"}`, id, strings.Repeat("x", 940)))
}
func queueValue(count int) []byte {
	rows := make([]string, count)
	for i := range rows {
		rows[i] = fmt.Sprintf("t%08d", i)
	}
	data, _ := json.Marshal(rows)
	return data
}
func fixtureRequest(f fixture) CommitRequest {
	req := CommitRequest{}
	switch {
	case f.tracks > 0:
		for i := 0; i < f.batch; i++ {
			req.Entities = append(req.Entities, EntityChange{Collection: "tracks", ID: fmt.Sprintf("t%08d", i), Value: trackValue(i)})
		}
	case f.history > 0:
		for i := 0; i < f.batch; i++ {
			req.Appends = append(req.Appends, AppendRecord{Stream: "history", Value: []byte(`{"trackId":"t"}`)})
		}
	case f.queue > 0:
		req.Entities = []EntityChange{{Collection: "queues", ID: "main", Value: queueValue(f.queue)}}
	}
	return req
}
func seedFixture(tb testing.TB, r Repository, f fixture) {
	tb.Helper()
	ctx := context.Background()
	for start := 0; start < f.tracks; start += 1000 {
		req := CommitRequest{}
		for i := start; i < start+1000 && i < f.tracks; i++ {
			req.Entities = append(req.Entities, EntityChange{Collection: "tracks", ID: fmt.Sprintf("t%08d", i), Value: trackValue(i)})
		}
		if _, err := r.Commit(ctx, req); err != nil {
			tb.Fatal(err)
		}
	}
	for start := 0; start < f.history; start += 1000 {
		req := CommitRequest{}
		for i := start; i < start+1000 && i < f.history; i++ {
			req.Appends = append(req.Appends, AppendRecord{Stream: "history", Value: []byte(`{"trackId":"t"}`)})
		}
		if _, err := r.Commit(ctx, req); err != nil {
			tb.Fatal(err)
		}
	}
	if f.queue > 0 {
		if _, err := r.Commit(ctx, fixtureRequest(f)); err != nil {
			tb.Fatal(err)
		}
	}
}
func readFixture(tb testing.TB, r Repository, f fixture, list bool) {
	tb.Helper()
	s, err := r.Snapshot(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	defer s.Close()
	switch {
	case f.tracks > 0:
		if list {
			rows, _ := s.List("tracks", ListOptions{Limit: 100})
			if len(rows) != 100 {
				tb.Fatal("incomplete page")
			}
		} else {
			if _, ok := s.Get("tracks", "t00000000"); !ok {
				tb.Fatal("missing track")
			}
		}
	case f.history > 0:
		limit := 1
		if list {
			limit = 100
		}
		rows, _ := s.ScanStream("history", "", limit)
		if len(rows) != limit {
			tb.Fatal("missing history")
		}
	case f.queue > 0:
		if list {
			rows, _ := s.List("queues", ListOptions{Limit: 100})
			if len(rows) != 1 {
				tb.Fatal("missing queue")
			}
		} else {
			if _, ok := s.Get("queues", "main"); !ok {
				tb.Fatal("missing queue")
			}
		}
	}
	if err := s.Err(); err != nil {
		tb.Fatal(err)
	}
}
func BenchmarkCommit(b *testing.B) {
	for _, e := range engines() {
		for _, f := range fixtures {
			b.Run(e.name+"/"+f.name, func(b *testing.B) {
				r, err := e.open(b.TempDir(), Options{})
				if err != nil {
					b.Fatal(err)
				}
				defer r.Close()
				seedFixture(b, r, f)
				req := fixtureRequest(f)
				b.Run("durable", func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := r.Commit(context.Background(), req); err != nil {
							b.Fatal(err)
						}
					}
				})
			})
			runtime.GC()
		}
	}
}
func BenchmarkSnapshot(b *testing.B) {
	for _, e := range engines() {
		for _, f := range fixtures {
			b.Run(e.name+"/"+f.name, func(b *testing.B) {
				r, err := e.open(b.TempDir(), Options{})
				if err != nil {
					b.Fatal(err)
				}
				defer r.Close()
				seedFixture(b, r, f)
				for _, list := range []bool{false, true} {
					name := "Get"
					if list {
						name = "List100"
					}
					b.Run(name, func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							readFixture(b, r, f, list)
						}
					})
				}
			})
			runtime.GC()
		}
	}
}

type measuredRun struct {
	Engine                                                    string
	Fixture                                                   string
	Run                                                       int
	Samples                                                   int
	CommitP95MS, CommitP99MS, GetP95MS, ListP95MS, RecoveryMS float64
	PeakHeapMiB, PeakRSSGrowthMiB                             float64
}

func percentile(values []time.Duration, p float64) float64 {
	v := append([]time.Duration(nil), values...)
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return float64(v[int(math.Ceil(p*float64(len(v))))-1]) / float64(time.Millisecond)
}

type memoryProbe struct {
	stop             chan struct{}
	done             chan struct{}
	mu               sync.Mutex
	base, peak       uint64
	rssBase, rssPeak uint64
}

func newMemoryProbe() *memoryProbe {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	p := &memoryProbe{stop: make(chan struct{}), done: make(chan struct{}), base: m.HeapInuse, peak: m.HeapInuse, rssBase: residentBytes()}
	p.rssPeak = p.rssBase
	go func() {
		defer close(p.done)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				p.sample()
			case <-p.stop:
				return
			}
		}
	}()
	return p
}
func (p *memoryProbe) sample() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	rss := residentBytes()
	p.mu.Lock()
	defer p.mu.Unlock()
	if m.HeapInuse > p.peak {
		p.peak = m.HeapInuse
	}
	if rss > p.rssPeak {
		p.rssPeak = rss
	}
}
func (p *memoryProbe) values() (float64, float64) {
	p.sample()
	p.mu.Lock()
	defer p.mu.Unlock()
	return float64(p.peak-p.base) / (1 << 20), float64(p.rssPeak-p.rssBase) / (1 << 20)
}
func (p *memoryProbe) close() { close(p.stop); <-p.done }

// TestMeasurements is opt-in because it includes full durable fixture setup.
// Six runs retain raw output; run zero is warm-up, the other five are compared.
func TestMeasurements(t *testing.T) {
	if os.Getenv("REPOSITORY_MEASURE") != "1" {
		t.Skip("set REPOSITORY_MEASURE=1 to collect durable latency and memory")
	}
	samples := 20
	var output *os.File
	if path := os.Getenv("REPOSITORY_MEASURE_OUTPUT"); path != "" {
		var err error
		output, err = os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer output.Close()
	}
	for _, e := range engines() {
		for _, f := range fixtures {
			t.Run(e.name+"/"+f.name, func(t *testing.T) {
				probe := newMemoryProbe()
				defer probe.close()
				dir := t.TempDir()
				r, err := e.open(dir, Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { r.Close() }()
				seedFixture(t, r, f)
				req := fixtureRequest(f)
				for run := 0; run < 6; run++ {
					var commit, get, list []time.Duration
					for i := 0; i < samples; i++ {
						start := time.Now()
						if _, err = r.Commit(context.Background(), req); err != nil {
							t.Fatal(err)
						}
						commit = append(commit, time.Since(start))
						probe.sample()
						start = time.Now()
						readFixture(t, r, f, false)
						get = append(get, time.Since(start))
						start = time.Now()
						readFixture(t, r, f, true)
						list = append(list, time.Since(start))
					}
					if err = r.Close(); err != nil {
						t.Fatal(err)
					}
					runtime.GC()
					start := time.Now()
					r, err = e.open(dir, Options{})
					recovery := time.Since(start)
					if err != nil {
						t.Fatal(err)
					}
					heap, rss := probe.values()
					row := measuredRun{e.name, f.name, run, samples, percentile(commit, .95), percentile(commit, .99), percentile(get, .95), percentile(list, .95), float64(recovery) / float64(time.Millisecond), heap, rss}
					data, err := json.Marshal(row)
					if err != nil {
						t.Fatal(err)
					}
					t.Log(string(data))
					if output != nil {
						if _, err = fmt.Fprintln(output, string(data)); err != nil {
							t.Fatal(err)
						}
						if err = output.Sync(); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
		}
	}
}
