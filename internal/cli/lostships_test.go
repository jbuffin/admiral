// The commands that bring back or dismiss a lost ship against the running Admiral.
package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

type lostServer struct {
	mu    sync.Mutex
	posts []string
}

func (s *lostServer) posted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.posts)
}

// newLostServer is a running Admiral for a scratch home; answers is keyed by POST path.
func newLostServer(t *testing.T, answers map[string]struct {
	code int
	body string
}) *lostServer {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	s := &lostServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/ships" {
			ship := func(session, name, fleet, status string) map[string]any {
				return map[string]any{"session": session, "name": name, "fleet": fleet, "harness": "claude", "status": status}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"home": home.ID(dir), "ships": []any{
				ship("saltpaw-ii", "Saltpaw II", "work", "lost"),
				ship("bravo", "Bravo", "work", "lost"),
				ship("twin", "Twin", "work", "lost"),
				ship("twin-2", "Twin", "home", "lost"),
				ship("cove", "Cove", "work", "anchored"),
				ship("drifter", "Drifter", "work", "underway"),
				ship("mole", "Mole", "work", "moored"),
			}})
			return
		}
		s.mu.Lock()
		s.posts = append(s.posts, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		a, ok := answers[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(a.code)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_PORT", port)
	return s
}

type answer = struct {
	code int
	body string
}

func runShips(args ...string) (string, error) {
	var out bytes.Buffer
	err := Ships(args, IO{Out: &out, Err: &out})
	return out.String(), err
}

func linesNaming(out, name string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, name) {
			n++
		}
	}
	return n
}

func TestShipsActsOnOneLostShipByItsNameUnquoted(t *testing.T) {
	for verb, code := range map[string]int{"resume": http.StatusCreated, "relaunch": http.StatusCreated, "dismiss": http.StatusOK} {
		t.Run(verb, func(t *testing.T) {
			path := "/api/ships/saltpaw-ii/" + verb
			body := `{"ship":{"session":"saltpaw-ii","name":"Saltpaw II"}}`
			if verb == "dismiss" {
				body = `{"dismissed":"saltpaw-ii"}`
			}
			s := newLostServer(t, map[string]answer{path: {code, body}})

			out, err := runShips(verb, "Saltpaw", "II")

			if err != nil || linesNaming(out, "Saltpaw II") != 1 {
				t.Errorf("ships %s = %v, printed %q; want one line naming Saltpaw II", verb, err, out)
			}
			if got := s.posted(); !slices.Equal(got, []string{"POST " + path}) {
				t.Errorf("sent %v, want POST %s", got, path)
			}
		})
	}
}

func TestShipsDismissesAnAnchoredShipAsTheRouteDoes(t *testing.T) {
	const path = "/api/ships/cove/dismiss"
	s := newLostServer(t, map[string]answer{path: {http.StatusOK, `{"dismissed":"cove"}`}})

	out, err := runShips("dismiss", "Cove")

	if got := s.posted(); err != nil || !slices.Equal(got, []string{"POST " + path}) {
		t.Errorf("ships dismiss Cove = %v, sent %v, printed %q; want POST %s", err, got, out, path)
	}
}

func TestShipsNamesIncludeLostShipsForCompletion(t *testing.T) {
	newLostServer(t, nil)

	out, err := runShips("--names")

	if err != nil || linesNaming(out, "Saltpaw II") != 1 {
		t.Errorf("ships --names = %v, printed %q; want the lost ship Saltpaw II", err, out)
	}
}

func TestShipsNamesForAnActAreTheShipsItActsOn(t *testing.T) {
	lost := []string{"Saltpaw II", "Bravo", "Twin", "Twin"}
	for verb, want := range map[string][]string{
		"resume": lost, "relaunch": lost, "dismiss": append(slices.Clone(lost), "Cove", "Mole"),
	} {
		t.Run(verb, func(t *testing.T) {
			newLostServer(t, nil)

			out, err := runShips("--names", "--for", verb)

			got := strings.Split(strings.TrimSpace(out), "\n")
			slices.Sort(got)
			slices.Sort(want)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("ships --names --for %s = %v %q, want %q", verb, err, got, want)
			}
		})
	}
}

func TestShipsSaysWhyALostShipCouldNotBeActedOn(t *testing.T) {
	for _, verb := range []string{"resume", "relaunch", "dismiss"} {
		t.Run(verb, func(t *testing.T) {
			newLostServer(t, map[string]answer{"/api/ships/bravo/" + verb: {http.StatusConflict, `{"error":"REFUSAL-MARKER"}`}})

			out, err := runShips(verb, "Bravo")

			if err == nil || !strings.Contains(out+err.Error(), "REFUSAL-MARKER") {
				t.Errorf("ships %s = %v, printed %q; want a failure saying why", verb, err, out)
			}
		})
	}
}

func TestShipsPrintsARefusalWithoutItsControlCharacters(t *testing.T) {
	newLostServer(t, map[string]answer{"/api/ships/bravo/relaunch": {http.StatusConflict, `{"error":"bad \u001b[31m order"}`}})

	out, err := runShips("relaunch", "Bravo")

	if err == nil || strings.ContainsRune(out+err.Error(), 0x1b) || !strings.Contains(out+err.Error(), "order") {
		t.Errorf("ships relaunch = %q %q, want the refusal with no escape in it", out, err)
	}
}

func TestShipsDoesNothingForANameThatIsNotOneShip(t *testing.T) {
	for _, c := range []struct {
		name string
		want []string
	}{
		{"Nobody", []string{"no ship", "Nobody"}},
		{"Twin", []string{"Twin", "fleet"}},
	} {
		for _, verb := range []string{"resume", "relaunch", "dismiss"} {
			t.Run(verb+" "+c.name, func(t *testing.T) {
				s := newLostServer(t, nil)

				_, err := runShips(verb, c.name)

				for _, w := range c.want {
					if err == nil || !strings.Contains(err.Error(), w) {
						t.Errorf("ships %s %s = %v, want it to say %q", verb, c.name, err, w)
					}
				}
				if got := s.posted(); len(got) != 0 {
					t.Errorf("sent %v, want nothing done", got)
				}
			})
		}
	}
}

func TestShipsResumeAllPrintsALinePerShipAndFailsWhenOneFailed(t *testing.T) {
	const ok = `{"session":"saltpaw-ii","name":"Saltpaw II","ship":{"session":"saltpaw-ii","name":"Saltpaw II"}}`
	for _, c := range []struct {
		name  string
		rows  string
		fails bool
	}{
		{"all resumed", ok, false},
		{"one refused", ok + `,{"session":"bravo","name":"Bravo","error":"REFUSAL-MARKER"}`, true},
		{"nothing to resume", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newLostServer(t, map[string]answer{"/api/lost/resume": {http.StatusOK, `{"ships":[` + c.rows + `]}`}})

			out, err := runShips("resume", "--all")

			if (err != nil) != c.fails {
				t.Errorf("ships resume --all = %v, want a failure: %v", err, c.fails)
			}
			if c.rows != "" && linesNaming(out, "Saltpaw II") != 1 {
				t.Errorf("printed %q, want one line for Saltpaw II", out)
			}
			if c.fails && (linesNaming(out, "Bravo") != 1 || !strings.Contains(out, "REFUSAL-MARKER")) {
				t.Errorf("printed %q, want one line for Bravo saying why", out)
			}
			if got := s.posted(); !slices.Equal(got, []string{"POST /api/lost/resume"}) {
				t.Errorf("sent %v, want the one call", got)
			}
		})
	}
}

func TestShipsSaysTheServerIsDownWhenAskedToActOnALostShip(t *testing.T) {
	for _, args := range [][]string{{"resume", "Bravo"}, {"resume", "--all"}, {"relaunch", "Bravo"}, {"dismiss", "Bravo"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Setenv("ADMIRAL_HOME", tmuxtest.Dir(t, "ls"))
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			_, port, _ := net.SplitHostPort(ln.Addr().String())
			_ = ln.Close()
			t.Setenv("ADMIRAL_PORT", port)

			_, err = runShips(args...)

			if err == nil || !strings.Contains(err.Error(), "running Admiral") {
				t.Errorf("ships %v = %v, want it to say Admiral is not running", args, err)
			}
		})
	}
}

func TestShipsListsALostShipAsLost(t *testing.T) {
	newLostServer(t, nil)

	out, err := runShips()

	var row string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Bravo\t") {
			row = line
		}
	}
	if err != nil || !strings.Contains(row, "\tlost") {
		t.Errorf("ships = %v, printed %q; want Bravo shown as lost", err, out)
	}
}

func TestBashCompletionOffersShipNamesToTheLostShipCommands(t *testing.T) {
	bin := t.TempDir()
	fake := "#!/bin/sh\n[ \"$1 $2\" = \"ships --names\" ] || exit 0\n" +
		"[ \"$3\" = --for ] && printf 'Saltpaw II\\n%s ship\\n' \"$4\"\n"
	testexe.Write(t, filepath.Join(bin, "admiral"), fake)
	for _, verb := range []string{"resume", "relaunch", "dismiss"} {
		script := bashCompletion + `COMP_WORDS=(admiral ships ` + verb + ` ""); COMP_CWORD=3; _admiral; printf '%s\n' "${COMPREPLY[@]}"`
		cmd := exec.Command("bash", "--norc", "-c", script)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}

		out, err := cmd.CombinedOutput()

		if err != nil || !strings.Contains(string(out), `Saltpaw\ II`) || !strings.Contains(string(out), verb+`\ ship`) {
			t.Errorf("completing ships %s = %q %v, want the names of the ships it acts on", verb, out, err)
		}
	}
}
