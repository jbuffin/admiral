package codexlive

import (
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioGetPeerPID is SIO_AF_UNIX_GETPEERPID in afunix.h: _WSAIOR(IOC_VENDOR, 256).
const sioGetPeerPID = 0x58000100

func peerPID(nc net.Conn) (int, error) {
	return onSocket(nc, func(fd int) (int, error) {
		var pid, n uint32
		// n is ignored: older Windows reports 0 bytes beside a good pid.
		err := windows.WSAIoctl(windows.Handle(fd), sioGetPeerPID, nil, 0,
			(*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
		return int(pid), err
	})
}
