//go:build unix

package codexlive

import (
	"errors"
	"net"
	"os"
	"syscall"
)

func ownedByUser(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// onSocket runs read on the connection's file descriptor.
func onSocket(nc net.Conn, read func(fd int) (int, error)) (n int, err error) {
	sc, ok := nc.(syscall.Conn)
	if !ok {
		return 0, errors.New("the connection has no file descriptor")
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	if cerr := raw.Control(func(fd uintptr) { n, err = read(int(fd)) }); cerr != nil {
		return 0, cerr
	}
	return n, err
}
