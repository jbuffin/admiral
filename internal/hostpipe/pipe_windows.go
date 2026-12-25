package hostpipe

import (
	"context"
	"errors"
	"fmt"
	"net"

	winio "github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

const pipeBuffer = 64 << 10

func currentUser() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("find your account: %w", err)
	}
	return user.User.Sid, nil
}

// Listen serves the home's pipe for this user alone. It fails while anything else serves the name.
func Listen(dir string) (net.Listener, error) {
	user, err := currentUser()
	if err != nil {
		return nil, err
	}
	// The owner is named, since an elevated process's objects would otherwise belong to Administrators.
	sddl := "O:" + user.String() + "D:P(A;;FA;;;" + user.String() + ")"
	return winio.ListenPipe(PipeName(dir), &winio.PipeConfig{SecurityDescriptor: sddl, InputBufferSize: pipeBuffer, OutputBufferSize: pipeBuffer})
}

// Dial connects to the host of the home at dir.
func Dial(ctx context.Context, dir string) (net.Conn, error) { return DialPipe(ctx, PipeName(dir)) }

// DialPipe connects to a host's pipe, and hangs up on one another account owns before a byte is sent.
func DialPipe(ctx context.Context, pipe string) (net.Conn, error) {
	conn, err := winio.DialPipeContext(ctx, pipe)
	switch {
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		return nil, fmt.Errorf("%w: %w", sessionhost.ErrNoHost, err)
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, fmt.Errorf("%w: %w", sessionhost.ErrNotOurHost, err)
	case err != nil:
		return nil, err
	}
	if err := ours(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func pipeHandle(conn net.Conn) (windows.Handle, error) {
	f, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return 0, fmt.Errorf("a %T is no pipe", conn)
	}
	return windows.Handle(f.Fd()), nil
}

// ours is nil for a pipe this user owns: whoever takes the name first would otherwise read what is sent.
func ours(conn net.Conn) error {
	h, err := pipeHandle(conn)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the owner of the session host's pipe: %w", err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read the owner of the session host's pipe: %w", err)
	}
	user, err := currentUser()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(user) {
		return sessionhost.ErrNotOurHost
	}
	return nil
}
