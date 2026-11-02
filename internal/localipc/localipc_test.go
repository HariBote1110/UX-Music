//go:build !windows

package localipc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
)

func TestLocalACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ipc")
	p := filepath.Join(dir, "api.sock")
	l, e := Listen(p)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	for path, mode := range map[string]os.FileMode{dir: 0700, p: 0600} {
		s, e := os.Stat(path)
		if e != nil || s.Mode().Perm() != mode {
			t.Fatalf("%s: %v %v", path, s, e)
		}
	}
	accepted := make(chan error, 1)
	go func() {
		c, e := l.Accept()
		if e == nil {
			e = checkPeer(c)
			c.Close()
		}
		accepted <- e
	}()
	c, e := net.Dial("unix", p)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if e := <-accepted; e != nil {
		t.Fatal(e)
	}
}
func TestLocalIsolation(t *testing.T) {
	l, e := Listen(filepath.Join(t.TempDir(), "a.sock"))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checked := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeWithPeerCheck(ctx, l, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("wrong uid reached handler") }), func(net.Conn) error { checked <- struct{}{}; return errors.New("wrong uid") })
	}()
	c, e := net.Dial("unix", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.Write([]byte("GET / HTTP/1.1\r\nHost: ipc\r\n\r\n"))
	select {
	case <-checked:
	case <-time.After(time.Second):
		t.Fatal("peer not checked")
	}
	c.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if n, _ := c.Read(b[:]); n != 0 {
		t.Fatal("peer received response")
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("server leaked")
	}
}

func TestLocalHTTPBridge(t *testing.T) {
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Register("getSettings", func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
		if r.Transport != "bridge" || r.Principal.Kind != apicore.Local {
			t.Error("incorrect IPC principal")
		}
		return apicore.Result{Status: 200, Body: map[string]bool{"ok": true}}, nil
	}); e != nil {
		t.Fatal(e)
	}
	h, e := NewRouter(apihttp.RouterOptions{Dispatcher: d})
	if e != nil {
		t.Fatal(e)
	}
	l, e := Listen(filepath.Join(t.TempDir(), "api.sock"))
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- Serve(ctx, l, h) }()
	transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", l.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second * 3}
	resp, e := client.Get("http://ipc/v1/local/settings")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	cancel()
	select {
	case e := <-finished:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("IPC server leaked")
	}
}
