package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// The running server closes a crew boat, so it knows to stop pushing it; with none, the CLI closes it in tmux.
func TestCrewCloseGoesThroughTheRunningServer(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "cx")
	sock := filepath.Join(dir, "tmux.sock")
	station := sessionhost.NewServer(tmux, sock)
	if err := station.StartSession(sessionhost.SessionSpec{Name: "alpha", Dir: dir, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"harness", "claude"}}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", dir)
	t.Setenv("ADMIRAL_REPORT", "")
	t.Setenv("ADMIRAL_AUTOPILOT", "")
	t.Setenv("ADMIRAL_SHIP", "alpha")
	if err := testexe.ChmodDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	refusals(t, true)

	for _, c := range []struct {
		name, boat, home string
		status           int
		asked, open      bool
		refused          bool
		fails            string
	}{
		{name: "this home's server closes it", boat: "one", home: home.ID(dir), status: http.StatusOK, asked: true, open: true},
		{name: "this home's server refuses", boat: "two", home: home.ID(dir), status: http.StatusInternalServerError, asked: true, open: true, fails: "tmux is stuck"},
		{name: "the server refuses this program", boat: "four", refused: true, open: true, fails: "likely doesn't trust this program"},
		{name: "no server of this home", boat: "three", home: home.ID(t.TempDir()), status: http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := station.StartCrew(sessionhost.CrewSpec{Session: "alpha", Name: c.boat, Harness: "claude", Dir: dir, Command: []string{"cat"}}); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var asked []string
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/ships", func(w http.ResponseWriter, _ *http.Request) {
				if c.refused {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ships": []any{}, "home": c.home})
			})
			mux.HandleFunc("POST /api/ships/{session}/crew/{name}/close", func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				asked = append(asked, r.PathValue("session")+"/"+r.PathValue("name"))
				w.WriteHeader(c.status)
				if c.status != http.StatusOK {
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "tmux is stuck"})
				}
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			u, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("ADMIRAL_PORT", u.Port())

			var out, errOut bytes.Buffer
			err = Crew([]string{"close", c.boat}, IO{In: strings.NewReader(""), Out: &out, Err: &errOut})

			if c.fails == "" && err != nil {
				t.Fatalf("crew close = %v", err)
			}
			if c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)) {
				t.Errorf("crew close = %v, want the server's %q", err, c.fails)
			}
			var want []string
			if c.asked {
				want = []string{"alpha/" + c.boat}
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(asked, want) {
				t.Errorf("the server was asked to close %q, want %q", asked, want)
			}
			boats, err := sessionhost.ReadCrew(tmux, sock, "alpha")
			if err != nil {
				t.Fatal(err)
			}
			if open := slices.ContainsFunc(boats, func(b sessionhost.Crew) bool { return b.Name == c.boat }); open != c.open {
				t.Errorf("the boat's window is open = %v, want %v", open, c.open)
			}
		})
	}
}
