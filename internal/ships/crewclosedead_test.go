package ships

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// lastSeen is a host still showing the ship and its crew boat as they were before the server died.
type lastSeen struct{ sessionhost.SessionHost }

func (lastSeen) Snapshot() ([]sessionhost.Session, bool) {
	return []sessionhost.Session{{Name: "dory", Options: map[string]string{"name": "Dory"},
		Crew: []sessionhost.Crew{{Name: "scribe", Session: "dory", PaneID: "%1"}}}}, false
}

func TestClosingACrewBoatOnADeadServerIsAServerError(t *testing.T) {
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
	s := &Service{Host: lastSeen{}, Launcher: &launcher.Launcher{Home: t.TempDir(), Tmux: tmux, Socket: sock}}
	mux := http.NewServeMux()
	s.Routes(mux)
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/dory/crew/scribe/close", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("code = %d %s, want 500", rec.Code, rec.Body.String())
	}
}
