//go:build !darwin && !linux

package server

import (
	"fmt"
	"net"
)

func cliCheckPeer(net.Conn) error {
	return fmt.Errorf("local IPC peer credentials are not supported yet on this platform")
}
