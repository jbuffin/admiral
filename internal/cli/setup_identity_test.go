package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

const identityNowhere = "/nonexistent/claude"

// identityStation is a station with no harness to find or probe, and no identity variable of the developer's.
func identityStation(t *testing.T, fleets string) (admiralDir string) {
	t.Helper()
	admiralDir = t.TempDir()
	testexe.SetHome(t, t.TempDir())
	t.Setenv("ADMIRAL_HOME", admiralDir)
	t.Setenv("PATH", "")
	isFile := hostIsFile
	t.Cleanup(func() { hostIsFile = isFile })
	hostIsFile = func(string) bool { return true } // a Git Bash on any Windows runner
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	if fleets != "" {
		writeFile(t, filepath.Join(admiralDir, config.FileName), `{"version":1,"fleets":{`+fleets+`}}`)
	}
	return admiralDir
}

func answerSetup(t *testing.T, fleets string) (string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "answers.json")
	writeFile(t, file, `{"fleets":{`+fleets+`}}`)
	var out bytes.Buffer
	err := Setup([]string{"--answers", file, "--yes"}, IO{In: strings.NewReader(""), Out: &out, Err: &out})
	return out.String(), err
}

// askSetup answers the questions about one fleet with Enter, but for the executable and the identity directory.
func askSetup(t *testing.T, key, identity string) string {
	t.Helper()
	in := []string{key, "", "", "claude", identityNowhere, identity, "", "", "n"}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Fleet(key); len(cfg.Fleets) > 1 || len(cfg.Fleets) == 1 && !ok {
		in = append(in, "") // the default fleet
	}
	in = append(in, "n", "y", "n", "n") // Tailscale, write, Commodore
	var out bytes.Buffer
	if err := Setup(nil, IO{In: strings.NewReader(strings.Join(in, "\n") + "\n"), Out: &out, Err: &out}); err != nil {
		t.Fatalf("Setup: %v\n%s", err, out.String())
	}
	return out.String()
}

// dockVar is the variable as config.json holds it, and whether it holds it at all.
func dockVar(t *testing.T, dir, fleet, harness, name string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Fleets map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	var dock struct{ Env map[string]string }
	if err := json.Unmarshal(cfg.Fleets[fleet][harness], &dock); err != nil {
		t.Fatalf("fleets.%s.%s: %v in %s", fleet, harness, err, data)
	}
	v, ok := dock.Env[name]
	return v, ok
}

func wantClaudeDir(t *testing.T, dir, fleet, want string) {
	t.Helper()
	got, ok := dockVar(t, dir, fleet, "claude", "CLAUDE_CONFIG_DIR")
	if want == "" && ok {
		t.Errorf("fleet %s: CLAUDE_CONFIG_DIR = %q, want it left unwritten", fleet, got)
	}
	if want != "" && got != want {
		t.Errorf("fleet %s: CLAUDE_CONFIG_DIR = %q (written %v), want %q", fleet, got, ok, want)
	}
}

const (
	bareClaude   = `"claude":{"executable":"` + identityNowhere + `"}`
	bareFleet    = `"work":{"name":"Work",` + bareClaude + `}`
	defaultFleet = `"work":{"name":"Work","claude":{"executable":"` + identityNowhere + `","env":{"CLAUDE_CONFIG_DIR":"~/.claude"}}}`
)

func TestSetupAnswersWithNoClaudeIdentityWriteNoneButKeepCodexsDefault(t *testing.T) {
	dir := identityStation(t, "")
	if out, err := answerSetup(t, `"work":{"name":"Work",`+bareClaude+`,"codex":{"executable":"/nonexistent/codex"}}`); err != nil {
		t.Fatalf("Setup: %v\n%s", err, out)
	}
	wantClaudeDir(t, dir, "work", "")
	if got, _ := dockVar(t, dir, "work", "codex", "CODEX_HOME"); got != "~/.codex" {
		t.Errorf("CODEX_HOME = %q, want ~/.codex", got)
	}
}

func TestSetupAnswersKeepAnExplicitDefaultClaudeDirectory(t *testing.T) {
	dir := identityStation(t, "")
	if out, err := answerSetup(t, defaultFleet); err != nil {
		t.Fatalf("Setup: %v\n%s", err, out)
	}
	wantClaudeDir(t, dir, "work", "~/.claude")
}

func TestSetupAnswersWriteTheClaudeDirectorySetupInherited(t *testing.T) {
	for _, inherited := range []string{"~/.claude-shell", "~/.claude"} {
		dir := identityStation(t, "")
		t.Setenv("CLAUDE_CONFIG_DIR", inherited)
		if out, err := answerSetup(t, bareFleet); err != nil {
			t.Fatalf("Setup: %v\n%s", err, out)
		}
		wantClaudeDir(t, dir, "work", inherited)
	}
}

func TestSetupRefusesTwoNewClaudeFleetsWithNoIdentity(t *testing.T) {
	identityStation(t, "")
	out, err := answerSetup(t, bareFleet+`,"home":{"name":"Home",`+bareClaude+`}`)
	if err == nil || !strings.Contains(err.Error(), "give each fleet its own") {
		t.Errorf("Setup = %v, output %q; want the shared folder refused", err, out)
	}
}

func TestSetupLeavesAStoredDockAsItIs(t *testing.T) {
	for name, stored := range map[string]struct{ fleet, want string }{
		"without the variable": {bareFleet, ""},
		"with the variable":    {defaultFleet, "~/.claude"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := identityStation(t, stored.fleet)
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), "inherited"))
			if out, err := answerSetup(t, `"work":{"name":"Renamed","claude":{}}`); err != nil {
				t.Fatalf("Setup: %v\n%s", err, out)
			}
			wantClaudeDir(t, dir, "work", stored.want)
			askSetup(t, "work", "")
			wantClaudeDir(t, dir, "work", stored.want)
			if out := askSetup(t, "work", ""); !strings.Contains(out, "No changes.") {
				t.Errorf("Enter on every question of a second run says:\n%s", out)
			}
		})
	}
}

func TestSetupAtThePromptWritesOnlyAnIdentityThatWasChosen(t *testing.T) {
	for name, c := range map[string]struct{ typed, inherited, want string }{
		"Enter on the plain default": {},
		"a typed default":            {typed: "~/.claude", want: "~/.claude"},
		"a typed folder":             {typed: "~/.claude-mine", want: "~/.claude-mine"},
		"Enter on the inherited one": {inherited: "~/.claude-shell", want: "~/.claude-shell"},
		"an inherited default":       {inherited: "~/.claude", want: "~/.claude"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := identityStation(t, "")
			if c.inherited != "" {
				t.Setenv("CLAUDE_CONFIG_DIR", c.inherited)
			}
			askSetup(t, "work", c.typed)
			wantClaudeDir(t, dir, "work", c.want)
		})
	}
}

// Unwritten, the second dock would be filled with the folder the first one runs on.
func TestSetupAtThePromptGivesASecondFleetItsOwnFolder(t *testing.T) {
	for name, c := range map[string]struct{ inherited, want string }{
		"the first took the default":       {"", "~/.claude-home"},
		"the first took the inherited one": {"~/.claude-shell", "~/.claude"},
	} {
		t.Run(name, func(t *testing.T) {
			first := bareFleet
			if c.inherited != "" {
				first = `"work":{"name":"Work","claude":{"executable":"` + identityNowhere + `","env":{"CLAUDE_CONFIG_DIR":"` + c.inherited + `"}}}`
			}
			dir := identityStation(t, first)
			if c.inherited != "" {
				t.Setenv("CLAUDE_CONFIG_DIR", c.inherited)
			}
			askSetup(t, "home", "")
			wantClaudeDir(t, dir, "home", c.want)
		})
	}
}

// A detected ~/.claude-<key> must not move a fleet that already runs without the variable.
func TestSetupAtThePromptKeepsAStoredDockOffADetectedFolder(t *testing.T) {
	dir := identityStation(t, bareFleet)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".claude-work"), 0o700); err != nil {
		t.Fatal(err)
	}
	askSetup(t, "work", "")
	wantClaudeDir(t, dir, "work", "")
}

// The first fleet may run on the plain default or on the shell's folder, whichever the server holds.
func TestSetupCountsAStoredDockWithoutAFolderAsUsingBoth(t *testing.T) {
	station := func(t *testing.T) string {
		dir := identityStation(t, bareFleet)
		t.Setenv("CLAUDE_CONFIG_DIR", "~/.claude-other")
		return dir
	}
	t.Run("Enter gives the second fleet its own", func(t *testing.T) {
		dir := station(t)
		askSetup(t, "home", "")
		wantClaudeDir(t, dir, "home", "~/.claude-home")
	})
	for _, folder := range []string{"~/.claude", "~/.claude-other"} {
		t.Run("the answers name "+folder, func(t *testing.T) {
			station(t)
			out, err := answerSetup(t, `"home":{"name":"Home","claude":{"executable":"`+identityNowhere+`","env":{"CLAUDE_CONFIG_DIR":"`+folder+`"}}}`)
			if err == nil || !strings.Contains(err.Error(), "give each fleet its own") {
				t.Errorf("Setup = %v, output %q; want the shared folder refused", err, out)
			}
		})
	}
}

func TestFleetEditAcceptsAFleetThatSharesNoFolder(t *testing.T) {
	ownFolder := `"home":{"name":"Home","claude":{"executable":"` + identityNowhere + `","env":{"CLAUDE_CONFIG_DIR":"~/.claude-home"}}}`
	plainDefault := strings.Replace(ownFolder, "~/.claude-home", "~/.claude", 1)
	for name, c := range map[string]struct{ fleets, edit string }{
		"the only fleet":           {bareFleet, "work"},
		"the one without a folder": {bareFleet + "," + ownFolder, "work"},
		"the one with a folder":    {bareFleet + "," + ownFolder, "home"},
		// Stored before the two counted as shared, so an edit that moves neither still saves.
		"the plain default beside one without": {bareFleet + "," + plainDefault, "home"},
		"the one without beside plain default": {bareFleet + "," + plainDefault, "work"},
	} {
		t.Run(name, func(t *testing.T) {
			identityStation(t, c.fleets)
			t.Setenv("CLAUDE_CONFIG_DIR", "~/.claude-other")
			var out bytes.Buffer
			if err := Fleet([]string{"edit", c.edit, "--color", "#123456"}, IO{In: strings.NewReader(""), Out: &out, Err: &out}); err != nil {
				t.Errorf("fleet edit %s: %v\n%s", c.edit, err, out.String())
			}
		})
	}
}

func TestFleetEditRefusesAMoveOntoAFolderAStoredDockMayUse(t *testing.T) {
	identityStation(t, bareFleet+`,"home":{"name":"Home","claude":{"executable":"`+identityNowhere+`","env":{"CLAUDE_CONFIG_DIR":"~/.claude-home"}}}`)
	t.Setenv("CLAUDE_CONFIG_DIR", "~/.claude-other")
	for _, edit := range [][]string{{"--env", "claude=CLAUDE_CONFIG_DIR=~/.claude"}, {"--unset-env", "claude=CLAUDE_CONFIG_DIR"}} {
		var out bytes.Buffer
		err := Fleet(append([]string{"edit", "home"}, edit...), IO{In: strings.NewReader(""), Out: &out, Err: &out})
		if err == nil || !strings.Contains(err.Error(), "give each fleet its own") {
			t.Errorf("fleet edit home %v = %v; want the shared folder refused", edit, err)
		}
	}
}
