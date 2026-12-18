package codexlive

import (
	"net"

	"golang.org/x/sys/unix"
)

func peerPID(nc net.Conn) (int, error) {
	return onSocket(nc, func(fd int) (int, error) {
		cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			return 0, err
		}
		return int(cred.Pid), nil
	})
}
