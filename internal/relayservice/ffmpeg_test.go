package relayservice

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"
)

func TestADTSFragmentedInput(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan struct{})
	frames := [][]byte{frame(1), frame(2)}
	go func() {
		defer close(done)
		defer writer.Close()
		for _, b := range frames {
			for _, v := range b {
				if _, e := writer.Write([]byte{v}); e != nil {
					return
				}
			}
		}
	}()
	f := &ffmpegFrames{out: reader}
	for _, want := range frames {
		got, e := f.Next(ctx)
		if e != nil || !bytes.Equal(got, want) {
			t.Fatal(got, e)
		}
	}
	reader.Close()
	<-done
}

type observedRead struct {
	io.ReadCloser
	started chan struct{}
	once    sync.Once
}

func (r *observedRead) Read(b []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	return r.ReadCloser.Read(b)
}
func TestADTSReadCancellation(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	defer reader.Close()
	observed := &observedRead{ReadCloser: reader, started: make(chan struct{})}
	f := &ffmpegFrames{out: observed}
	c, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, e := f.Next(c); done <- e }()
	<-observed.started
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("missing cancellation")
		}
	case <-time.After(time.Second):
		reader.Close()
		<-done
		t.Fatal("read ignored cancellation")
	}
}
