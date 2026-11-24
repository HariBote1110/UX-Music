//go:build darwin

package server

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func cliCheckPeer(conn net.Conn) error {
	peer, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("Unix connection required")
	}
	raw, err := peer.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var peerErr error
	err = raw.Control(func(fd uintptr) { cred, peerErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED) })
	if err != nil {
		return err
	}
	if peerErr != nil {
		return peerErr
	}
	// Xucred carries the peer's EFFECTIVE uid; compare it with ours.
	if cred.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("peer uid mismatch")
	}
	return nil
}
