// Package localipc serves HTTP over an OS-authenticated local connection.
package localipc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"ux-music-sidecar/internal/apihttp"
)

type PeerCheck func(net.Conn) error

func NewRouter(o apihttp.RouterOptions) (http.Handler, error) { return apihttp.NewBridgeRouter(o) }
func Serve(ctx context.Context, l net.Listener, h http.Handler) error {
	return ServeWithPeerCheck(ctx, l, h, checkPeer)
}

// ServeWithPeerCheck allows deterministic peer rejection tests. Production
// callers should use Serve, which always uses the platform credential check.
func ServeWithPeerCheck(ctx context.Context, l net.Listener, h http.Handler, check PeerCheck) error {
	if check == nil {
		return errors.New("peer check required")
	}
	server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-ctx.Done():
			_ = server.Close()
			_ = l.Close()
		case <-done:
		}
	}()
	e := server.Serve(&checkedListener{Listener: l, check: check})
	_ = server.Close()
	close(done)
	<-exited
	if errors.Is(e, http.ErrServerClosed) || ctx.Err() != nil {
		return nil
	}
	return e
}

type checkedListener struct {
	net.Listener
	check PeerCheck
}

func (l *checkedListener) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		if e = l.check(c); e != nil {
			_ = c.Close()
			continue
		}
		return c, nil
	}
}
