package hostpipe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"unsafe"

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

// userOnly is the security descriptor of a host's pipe.
func userOnly(user *windows.SID) string {
	// The owner is named, since an elevated process's objects would otherwise belong to Administrators.
	return "O:" + user.String() + "D:P(A;;FA;;;" + user.String() + ")"
}

// Listen serves the home's pipe for this user alone. It fails while anything else serves the name.
func Listen(dir string) (net.Listener, error) {
	user, err := currentUser()
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(PipeName(dir), &winio.PipeConfig{SecurityDescriptor: userOnly(user), InputBufferSize: pipeBuffer, OutputBufferSize: pipeBuffer})
}

// Dial connects to the host of the home at dir.
func Dial(ctx context.Context, dir string) (net.Conn, error) { return DialPipe(ctx, PipeName(dir)) }

// DialPipe connects to a host's pipe, and hangs up on one another account or a less trusted process made
// before a byte is sent.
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
	user, err := currentUser()
	if err == nil {
		err = ours(conn, user)
	}
	if err != nil {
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

// ours is nil for a pipe that user owns, made at this process's integrity level or above: whoever takes the
// name first would otherwise read what is sent.
func ours(conn net.Conn, user *windows.SID) error {
	h, err := pipeHandle(conn)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the owner of the session host's pipe: %w", err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read the owner of the session host's pipe: %w", err)
	}
	if owner == nil || !owner.Equals(user) {
		return sessionhost.ErrNotOurHost
	}
	made, err := labelOf(sd)
	if err != nil {
		return fmt.Errorf("read the integrity label of the session host's pipe: %w", err)
	}
	mine, err := ownLevel()
	if err != nil {
		return fmt.Errorf("read your integrity level: %w", err)
	}
	// The same user's sandboxed processes own what they make, so the owner alone does not tell.
	if made < mine {
		return sessionhost.ErrNotOurHost
	}
	return nil
}

// An integrity level is the last part of its SID.
func level(sid *windows.SID) uint32 { return sid.SubAuthority(uint32(sid.SubAuthorityCount()) - 1) }

const (
	mediumLevel           = 0x2000
	mandatoryLabelACEType = 0x11
)

// labelOf is sd's integrity level; what carries no label is medium.
func labelOf(sd *windows.SECURITY_DESCRIPTOR) (uint32, error) {
	sacl, _, err := sd.SACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && sacl == nil {
		return mediumLevel, nil
	}
	if err != nil {
		return 0, err
	}
	for i := range uint32(sacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(sacl, i, &ace); err != nil {
			return 0, err
		}
		// A label entry is laid out as an access entry is.
		if ace.Header.AceType == mandatoryLabelACEType {
			return level((*windows.SID)(unsafe.Pointer(&ace.SidStart))), nil
		}
	}
	return mediumLevel, nil
}

func ownLevel() (uint32, error) {
	token := windows.GetCurrentProcessToken()
	var size uint32
	err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &size)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return 0, err
	}
	buf := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], size, &size); err != nil {
		return 0, err
	}
	return level((*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0])).Label.Sid), nil
}
