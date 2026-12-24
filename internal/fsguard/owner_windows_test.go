package fsguard

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/testexe"
)

// ownedFixtures makes a directory, a file and a bound AF_UNIX socket that belong to this user.
func ownedFixtures(t *testing.T) map[string]string {
	t.Helper()
	if err := testexe.OwnNewFiles(); err != nil {
		t.Fatal(err)
	}
	// Short, so the socket path stays under the 108-byte limit.
	dir, err := os.MkdirTemp("", "own")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	file, sock := filepath.Join(dir, "f"), filepath.Join(dir, "s.sock")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return map[string]string{"a directory": dir, "a file": file, "a socket": sock}
}

func TestWindowsAcceptsWhatTheCurrentUserOwns(t *testing.T) {
	made := ownedFixtures(t)
	for name, path := range made {
		if !OwnedByCurrentUser(path) {
			t.Errorf("%s this user made is refused", name)
		}
	}
	if OwnedByCurrentUser(filepath.Join(made["a directory"], "missing")) {
		t.Error("a path that is not there is accepted")
	}
}

func TestWindowsRefusesAnotherUsersSID(t *testing.T) {
	made := ownedFixtures(t)
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	was := lookupOwner
	t.Cleanup(func() { lookupOwner = was })
	// Accepted first, so a refusal below is the seam's doing.
	lookupOwner = func(string) (*windows.SID, error) { return self.User.Sid, nil }
	for name, path := range made {
		if !OwnedByCurrentUser(path) {
			t.Errorf("%s owned by this user's SID is refused", name)
		}
	}
	lookupOwner = func(string) (*windows.SID, error) { return system, nil }
	for name, path := range made {
		if OwnedByCurrentUser(path) {
			t.Errorf("%s owned by another SID is accepted", name)
		}
	}
}
