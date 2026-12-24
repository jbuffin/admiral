//go:build !darwin && !linux && !windows

package codexlive

import (
	"errors"
	"net"
)

func peerPID(net.Conn) (int, error) { return 0, errors.ErrUnsupported }
