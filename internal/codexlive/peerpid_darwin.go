package codexlive

import (
	"net"

	"golang.org/x/sys/unix"
)

func peerPID(nc net.Conn) (int, error) {
	return onSocket(nc, func(fd int) (int, error) {
		return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	})
}
