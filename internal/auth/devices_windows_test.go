// devices.json saved while another program holds it open.
package auth_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/auth"
)

func TestNewReplacesDevicesHeldOpenShareDelete(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "devices.json")
	// Long idle, so New drops it and saves the file.
	stale := `{"devices":[{"id":"stale-device","name":"old","tokenHash":"x","pairedAt":"2000-01-01T00:00:00Z","lastSeen":"2000-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if _, err := auth.New(home, "4000"); err != nil {
		t.Fatalf("New: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(got), "stale-device") {
		t.Errorf("devices.json = %s, %v; want the idle device gone", got, err)
	}
}
