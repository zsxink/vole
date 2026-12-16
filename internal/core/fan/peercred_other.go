//go:build !darwin

package fan

import "net"

func peerUID(net.Conn) (uint32, bool) { return 0, false }
