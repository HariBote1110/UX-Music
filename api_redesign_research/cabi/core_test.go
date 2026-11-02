package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func request(op string, ms int, deadline string) []byte {
	return []byte(fmt.Sprintf(`{"apiMajor":1,"requestId":"00000000-0000-4000-8000-000000000001","operation":%q,"payload":{"ms":%d},"deadlineAt":%q}`, op, ms, deadline))
}
func TestCancelCompleteExactlyOnce(t *testing.T) {
	p := newPool(8, 64)
	p.start()
	const n = 4000
	counts := make([]atomic.Int32, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		for {
			rc := p.invoke(request("echo", 0, ""), uint64(i), func(h uint64, s int32, b []byte) { counts[h].Add(1); wg.Done() })
			if rc == 0 {
				break
			}
			if rc != rateLimited {
				t.Fatal(rc)
			}
			time.Sleep(time.Microsecond)
		}
		go p.cancel(uint64(i))
	}
	wg.Wait()
	if rc := p.shutdown(time.Second); rc != 0 {
		t.Fatal(rc)
	}
	for i := range counts {
		if counts[i].Load() != 1 {
			t.Fatal(i, counts[i].Load())
		}
	}
}
func TestShutdownBarrierAndTimeout(t *testing.T) {
	p := newPool(1, 2)
	p.start()
	entered, release := make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	if p.invoke(request("echo", 0, ""), 1, func(uint64, int32, []byte) { close(entered); <-release; count.Add(1) }) != 0 {
		t.Fatal("invoke")
	}
	<-entered
	done := make(chan int32, 1)
	go func() { done <- p.shutdown(time.Millisecond) }()
	time.Sleep(10 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("returned with live callback")
	default:
	}
	if p.invoke(request("echo", 0, ""), 2, func(uint64, int32, []byte) {}) != shuttingDown {
		t.Fatal("accepting")
	}
	close(release)
	if rc := <-done; rc != timedOut {
		t.Fatal(rc)
	}
	before := count.Load()
	time.Sleep(20 * time.Millisecond)
	if count.Load() != before || before != 1 {
		t.Fatal("late callback")
	}
	if p.start() != 0 {
		t.Fatal("restart")
	}
	p.shutdown(time.Second)
}
func TestQueueDeadlineAndValidation(t *testing.T) {
	p := newPool(1, 1)
	cb := func(uint64, int32, []byte) {}
	if p.invoke(request("echo", 0, ""), 1, cb) != notStarted {
		t.Fatal("not started")
	}
	p.start()
	entered, release := make(chan struct{}), make(chan struct{})
	p.invoke(request("echo", 0, ""), 1, func(uint64, int32, []byte) { close(entered); <-release })
	<-entered
	results := make(chan []byte, 1)
	past := time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	if p.invoke(request("sleep", 100, past), 2, func(_ uint64, s int32, b []byte) {
		if s != failed {
			t.Error(s)
		}
		results <- b
	}) != 0 {
		t.Fatal("queue")
	}
	if p.invoke(request("echo", 0, ""), 3, cb) != rateLimited {
		t.Fatal("unbounded")
	}
	if p.invoke(request("echo", 0, ""), 2, cb) != invalid {
		t.Fatal("duplicate")
	}
	close(release)
	var r map[string]any
	json.Unmarshal(<-results, &r)
	if r["kind"] != "failure" || r["error"].(map[string]any)["code"] != "deadline_exceeded" {
		t.Fatal(r)
	}
	p.shutdown(time.Second)
}
func TestCancellationAndFailure(t *testing.T) {
	for _, op := range []string{"sleep", "fail", "echo"} {
		p := newPool(1, 2)
		p.start()
		done := make(chan int32, 1)
		p.invoke(request(op, 5000, ""), 1, func(_ uint64, s int32, b []byte) {
			if !json.Valid(b) {
				t.Error("json")
			}
			done <- s
		})
		if op == "sleep" {
			p.cancel(1)
		}
		s := <-done
		expected := ok
		if op == "sleep" {
			expected = cancelled
		}
		if op == "fail" {
			expected = failed
		}
		if s != expected {
			t.Fatal(op, s)
		}
		p.cancel(1)
		p.shutdown(time.Second)
	}
	p := newPool(1, 1)
	p.start()
	for _, b := range [][]byte{[]byte("bad"), request("unknown", 0, ""), request("sleep", -1, ""), request("echo", 0, "bad")} {
		if p.invoke(b, 1, func(uint64, int32, []byte) {}) != invalid {
			t.Fatal(string(b))
		}
	}
	p.shutdown(time.Second)
}
func TestClockTornReads(t *testing.T) {
	for _, c := range []clockStore{&seqClock{}, newPointerClock()} {
		done := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := uint64(1); i <= 100000; i++ {
				c.write(sample(i))
			}
			close(done)
		}()
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					s := c.read()
					if s.Generation != 0 && (s.Position != float64(s.Generation) || s.Duration != 2*s.Position || s.Rate != 3*s.Position || s.Observed != int64(s.Generation) || s.State != uint32(s.Generation) || s.Sequence != 2*s.Generation) {
						t.Error("torn", s)
						return
					}
					select {
					case <-done:
						return
					default:
					}
				}
			}()
		}
		wg.Wait()
	}
}
func BenchmarkClock(b *testing.B) {
	for name, c := range map[string]clockStore{"seqlock": &seqClock{}, "pointer": newPointerClock()} {
		c.write(sample(1))
		b.Run(name+"/read", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				clockSink = c.read()
			}
		})
		b.Run(name+"/write", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				c.write(sample(uint64(i + 1)))
			}
		})
		b.Run(name+"/contended", func(b *testing.B) {
			done := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := uint64(1); ; i++ {
					select {
					case <-done:
						return
					default:
						c.write(sample(i))
					}
				}
			}()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				clockSink = c.read()
			}
			b.StopTimer()
			close(done)
			wg.Wait()
		})
	}
}

var clockSink clockValue

func TestWorkerBoundAndQueuedCancellation(t *testing.T) {
	p := newPool(8, 64)
	p.start()
	entered := make(chan struct{}, 8)
	release := make(chan struct{})
	var completed atomic.Int32
	for i := uint64(0); i < 8; i++ {
		if p.invoke(request("echo", 0, ""), i, func(uint64, int32, []byte) { entered <- struct{}{}; <-release; completed.Add(1) }) != 0 {
			t.Fatal("worker admission")
		}
		<-entered
	}
	statuses := make(chan int32, 64)
	for i := uint64(8); i < 72; i++ {
		if p.invoke(request("sleep", 60000, ""), i, func(_ uint64, s int32, _ []byte) { statuses <- s; completed.Add(1) }) != 0 {
			t.Fatal("queue admission")
		}
		p.cancel(i)
	}
	if p.invoke(request("echo", 0, ""), 72, func(uint64, int32, []byte) { t.Error("rejected callback") }) != rateLimited {
		t.Fatal("capacity")
	}
	close(release)
	for i := 0; i < 64; i++ {
		if s := <-statuses; s != cancelled {
			t.Fatal(s)
		}
	}
	if p.shutdown(time.Second) != 0 || completed.Load() != 72 {
		t.Fatal("drain", completed.Load())
	}
}

func TestRunningDeadline(t *testing.T) {
	p := newPool(1, 1)
	p.start()
	done := make(chan []byte, 1)
	deadline := time.Now().Add(20 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	if p.invoke(request("sleep", 60000, deadline), 1, func(_ uint64, s int32, b []byte) {
		if s != failed {
			t.Error(s)
		}
		done <- b
	}) != 0 {
		t.Fatal("admission")
	}
	select {
	case b := <-done:
		var r struct{ Error struct{ Code string } }
		if json.Unmarshal(b, &r) != nil || r.Error.Code != "deadline_exceeded" {
			t.Fatal(string(b))
		}
	case <-time.After(time.Second):
		t.Fatal("deadline did not cancel operation")
	}
	p.shutdown(time.Second)
}
