//go:build darwin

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
	var cred *unix.Xucred
	var peerErr error
	e = raw.Control(func(fd uintptr) { cred, peerErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED) })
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
