// `admiral crew list --json` says what each crew boat may write.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestCrewListJSONCarriesEachBoatsAccess(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	home := tmuxtest.Dir(t, "ca")
	sock := filepath.Join(home, "tmux.sock")
	harness := filepath.Join(home, "claude")
	testexe.Write(t, harness, "#!/bin/sh\nexec cat\n")
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":"` + harness + `"}}}}`
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: home, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"fleet", "work"}, {"harness", "claude"}, {"dir", home}}}
	if err := sessionhost.NewServer(tmux, sock).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	// A boat from before Admiral recorded access.
	if _, err := sessionhost.OpenAt(tmux, sock).StartPane(context.Background(), "alpha", sessionhost.PaneSpec{
		Name: "old", Harness: "claude", Dir: home, Env: map[string]string{"PATH": os.Getenv("PATH")}, Command: []string{"cat"}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", home)
	t.Setenv("ADMIRAL_SHIP", "alpha")
	for _, name := range []string{"ADMIRAL_REPORT", "ADMIRAL_AUTOPILOT", launcher.ScoutEnv, "TMUX", "TMUX_PANE"} {
		t.Setenv(name, "")
	}
	t.Setenv("ADMIRAL_SESSION_HOST", "tmux:"+tmux+":"+sock)
	var out, errOut bytes.Buffer
	if err := Crew([]string{"launch", "--name", "reader", "--dir", home, "--arg", "--disallowedTools", "--arg", "Edit", "--", "hello"}, IO{Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("crew launch = %v\n%s", err, errOut.String())
	}
	out.Reset()

	if err := Crew([]string{"list", "--json"}, IO{Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("crew list = %v\n%s", err, errOut.String())
	}
	var rows []struct {
		Name   string `json:"name"`
		Access string `json:"access"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatalf("crew list --json = %s: %v", out.String(), err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.Name] = r.Access
	}
	if len(got) != 2 || got["reader"] != "readonly-tools" || got["old"] != "unknown" {
		t.Errorf("access by boat = %v, want reader readonly-tools and old unknown\n%s", got, out.String())
	}
}
