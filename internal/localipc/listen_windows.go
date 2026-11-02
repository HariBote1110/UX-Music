//go:build windows

package localipc

import (
	"errors"
	"net"
)

func Listen(string) (net.Listener, error) {
	return nil, errors.New("local IPC is not supported yet on Windows")
}
