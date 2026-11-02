//go:build linux

package localipc

import (
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"os"
)

func checkPeer(c net.Conn) error {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("Unix connection required")
	}
	raw, e := u.SyscallConn()
	if e != nil {
		return e
	}
	var cred *unix.Ucred
	var peerErr error
	e = raw.Control(func(fd uintptr) { cred, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if e != nil {
		return e
	}
	if peerErr != nil {
		return peerErr
	}
	if cred.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("peer uid mismatch")
	}
	return nil
}
