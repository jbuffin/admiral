// `admiral crew` in a session host's pane, against the host core over an in-memory pipe.
package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestCrewLaunchListSendAndCloseInASessionHostsPane(t *testing.T) {
	newPipeRig(t)
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"harbor": map[string]any{"name": "Harbor",
		"claude": map[string]any{"executable": exe, "env": map[string]string{paneStandIn: "1"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, config.FileName), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_SHIP", "alpha")

	crew := func(args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if err := Crew(args, IO{Out: &out, Err: &errOut}); err != nil {
			t.Fatalf("crew %v = %v\n%s", args, err, errOut.String())
		}
		return out.String()
	}
	names := func() (got []string) {
		t.Helper()
		var rows []crewRow
		if err := json.Unmarshal([]byte(crew("list", "--json")), &rows); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			got = append(got, r.Name)
		}
		return got
	}
	crew("launch", "--name", "mate", "--dir", home, "--", "hello")
	if got := names(); len(got) != 1 || got[0] != "mate" {
		t.Fatalf("crew = %v, want mate", got)
	}
	crew("send", "mate", "over here")

	// A terminal of the engineer's own has no locator, and reaches the home's host by name.
	t.Setenv("ADMIRAL_SESSION_HOST", "")
	t.Setenv("ADMIRAL_PANE", "")
	old := pipeHosted
	pipeHosted = true
	t.Cleanup(func() { pipeHosted = old })
	if out := crew("list", "--ship", "alpha"); !strings.Contains(out, "mate") {
		t.Errorf("list outside a pane = %q", out)
	}
	crew("close", "mate")
	if got := names(); len(got) != 0 {
		t.Errorf("crew after close = %v", got)
	}
}
