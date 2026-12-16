//go:build darwin

package fan

import (
	"net"

	"golang.org/x/sys/unix"
)

// peerUID 返回 Unix socket 对端进程的 UID。
func peerUID(conn net.Conn) (uint32, bool) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *unix.Xucred
	var gerr error
	if err := raw.Control(func(fd uintptr) {
		cred, gerr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return 0, false
	}
	if gerr != nil || cred == nil {
		return 0, false
	}
	return cred.Uid, true
}
