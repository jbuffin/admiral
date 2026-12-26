// `admiral crew` and `admiral ships` in a pane whose ADMIRAL_HOME may not be its session host's.
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/hostpipe"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestAPanesCommandsRefuseAConfigHomeThatIsNotItsHosts(t *testing.T) {
	newPipeRig(t)
	hosts, other := t.TempDir(), t.TempDir()
	for _, dir := range []string{hosts, other} {
		if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(`{"version":1,"fleets":{"harbor":{"name":"Harbor"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A pane started before its host set ADMIRAL_HOME may carry none, or a relative one.
	unset := t.TempDir()
	t.Setenv("HOME", unset)
	t.Setenv("USERPROFILE", unset)
	t.Chdir(t.TempDir())
	inPane(t, sessionhost.PipeLocator(hostpipe.PipeName(hosts)), "%1")
	t.Setenv("ADMIRAL_SHIP", "alpha")

	commands := map[string]func(out IO) error{
		"crew list": func(o IO) error { return Crew([]string{"list"}, o) },
		"ships":     func(o IO) error { return Ships([]string{"--port", "1"}, o) },
	}
	for name, run := range commands {
		for _, c := range []struct {
			title, home string
			refused     bool
		}{
			{"its host's home", hosts, false},
			{"another home", other, true},
			{"no ADMIRAL_HOME", "", false},
			{"a relative ADMIRAL_HOME", "elsewhere", false},
		} {
			t.Run(name+" with "+c.title, func(t *testing.T) {
				t.Setenv("ADMIRAL_HOME", c.home)
				var out, errOut bytes.Buffer
				err := run(IO{Out: &out, Err: &errOut})
				switch {
				case c.refused && (err == nil || !strings.Contains(err.Error(), "ADMIRAL_HOME") || !strings.Contains(err.Error(), c.home)):
					t.Errorf("err = %v, want a refusal naming ADMIRAL_HOME\n%s", err, out.String())
				case !c.refused && err != nil:
					t.Errorf("refused: %v\n%s", err, errOut.String())
				}
			})
		}
	}
}
