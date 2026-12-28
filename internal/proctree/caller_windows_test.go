package proctree_test

import (
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/proctree"
)

// The restricted child below is this test binary: it connects and holds on until its input closes.
func TestMain(m *testing.M) {
	if addr := os.Getenv("ADMIRAL_TEST_DIAL"); addr != "" {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = c.Close()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func accept(t *testing.T, l net.Listener) (client, server netip.AddrPort) {
	t.Helper()
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return netip.MustParseAddrPort(c.RemoteAddr().String()), netip.MustParseAddrPort(c.LocalAddr().String())
}

func TestThisProcessIsATrustedCaller(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			if addr == "127.0.0.1:0" {
				t.Fatal(err)
			}
			t.Logf("no listener on %s: %v", addr, err)
			continue
		}
		defer l.Close()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if trusted, sure := proctree.TrustedCaller(accept(t, l)); !trusted || !sure {
			t.Errorf("%s: trusted %v, sure %v, want both", addr, trusted, sure)
		}
	}
}

func TestAChildWithARestrictedTokenIsNotATrustedCaller(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "ADMIRAL_TEST_DIAL="+l.Addr().String())
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Token: syscall.Token(restrictedToken(t))}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		// A child that died before connecting must not leave Accept waiting.
		_ = l.Close()
	}()
	defer func() {
		_ = stdin.Close()
		<-exited
	}()

	if trusted, sure := proctree.TrustedCaller(accept(t, l)); trusted || !sure {
		t.Errorf("trusted %v, sure %v, want a sure no", trusted, sure)
	}
}

// restrictedToken is this process's token with restricting SIDs, wide enough for a child to start under.
func restrictedToken(t *testing.T) windows.Token {
	t.Helper()
	var own windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &own); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = own.Close() })
	user, err := own.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	groups, err := own.GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}
	restrict := []windows.SIDAndAttributes{{Sid: user.User.Sid}}
	for _, g := range groups.AllGroups() {
		if g.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID {
			restrict = append(restrict, windows.SIDAndAttributes{Sid: g.Sid})
		}
	}
	for _, known := range []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinBuiltinUsersSid} {
		sid, err := windows.CreateWellKnownSid(known)
		if err != nil {
			t.Fatal(err)
		}
		restrict = append(restrict, windows.SIDAndAttributes{Sid: sid})
	}
	var token windows.Token
	create := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")
	ok, _, err := create.Call(uintptr(own), 0, 0, 0, 0, 0,
		uintptr(len(restrict)), uintptr(unsafe.Pointer(&restrict[0])), uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = token.Close() })
	return token
}
