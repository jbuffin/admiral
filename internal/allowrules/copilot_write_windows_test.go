package allowrules

// A Copilot write rule on Windows names the C:\ file Copilot logged.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

func copilotWrite(cwd, file string) Prompt {
	return allowed("alpha", "1", "copilot", permlog.Call{Tool: "write", Kind: "write", Cwd: cwd, Paths: []string{file}})
}

func TestWindowsACopilotWriteRuleIsWrittenBackAsCopilotLoggedIt(t *testing.T) {
	_, adm := admiralDirs(t)
	own := filepath.Join(adm, "reports", "alpha.json")
	got, refused := Candidates([]Prompt{copilotWrite("", own)}, nil, adm)
	if len(got) != 1 || got[0].Rule.Rule != "write("+own+")" {
		t.Errorf("candidates %v, refusals %+v, want write(%s)", got, refused, own)
	}
	for _, notAbsolute := range []string{`\foo`, `C:foo`} {
		refusedIn(t, adm, copilotWrite("", notAbsolute), "Copilot named no single absolute file")
	}
}

func TestWindowsACopilotWriteInTheWorktreeIsNotCalledOutsideIt(t *testing.T) {
	dir, adm := admiralDirs(t)
	work := filepath.Join(dir, "widgets")
	mkdir(t, work)
	for name, cwd := range map[string]string{"as logged": work, "other case": strings.ToUpper(work)} {
		t.Run(name, func(t *testing.T) {
			refusedIn(t, adm, copilotWrite(cwd, filepath.Join(work, "main.go")), "no other checkout of the repo shares")
		})
	}
}
