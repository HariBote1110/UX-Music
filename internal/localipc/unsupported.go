//go:build !darwin && !linux

package localipc

import (
	"errors"
	"net"
)

func checkPeer(net.Conn) error {
	return errors.New("local IPC peer credentials are not supported yet on this platform")
}
