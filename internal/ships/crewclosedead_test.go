package ships

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// lastSeen is a host still showing the ship and its crew boat as they were before the server died.
type lastSeen struct {
	sessionhost.SessionHost
	at string // "@socket" for a host of every server, "" for one server's tmux ids
}

func (h lastSeen) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return []sessionhost.Session{{Name: "dory", Options: map[string]string{"name": "Dory"}, PaneID: "%0" + h.at,
		Crew: []sessionhost.Crew{{Name: "scribe", Session: "dory", PaneID: "%1" + h.at}}}}, nil
}

func TestClosingACrewBoatOnADeadServerIsAServerError(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir, err := os.MkdirTemp("/tmp", "sa") // a longer socket path fails before tmux finds no server
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "none.sock")
	s := &Service{Host: lastSeen{}, Launcher: &launcher.Launcher{Home: t.TempDir(), Tmux: tmux, Socket: sock, Ops: sessionhost.OpenAt(tmux, sock)}}
	mux := http.NewServeMux()
	s.Routes(mux)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/dory/crew/scribe/close", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("code = %d %s, want 500", rec.Code, rec.Body.String())
	}
}

func TestAnsweringAShipOnADeadServerSaysItCouldNotBeRead(t *testing.T) {
	base := "/tmp" // short, for the socket path
	if runtime.GOOS == "windows" {
		base = ""
	}
	dir, err := os.MkdirTemp(base, "sa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := &Service{Host: lastSeen{SessionHost: sessionhost.Start(dir, nil), at: "@" + filepath.Join(dir, "tmux.sock")}}

	err = s.AnswerStop(context.Background(), "dory", StopAnswer{Reason: "permission", Choice: "yes"})

	if err == nil || !strings.Contains(err.Error(), "could not be read") {
		t.Errorf("AnswerStop = %v, want a ship that could not be read", err)
	}
}
