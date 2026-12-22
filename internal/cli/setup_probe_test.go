package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestSetupPrintsTheAdvisorOncePerFleetAsTheGateComputesIt(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "claude")
	testexe.Write(t, exe, "#!/bin/sh\n")
	fleet := config.Fleet{Key: "work", Name: "Work", Harnesses: []config.Harness{
		{Name: "claude", Executable: exe, Found: true},
	}}
	printed := func(store *capabilities.Store) string {
		var out bytes.Buffer
		printAdvisor(IO{Out: &out}, fleet, store)
		return out.String()
	}
	store := capabilities.Open(t.TempDir())
	if got := printed(store); !strings.Contains(got, "Advisor in fleet Work: not checked") {
		t.Errorf("before any judge result = %q, want not checked", got)
	}
	if err := store.RecordVersion("work", "claude", "2.1.300", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.Record("work", "claude", "2.1.300", capabilities.JudgeNoTools, capabilities.Result{Passed: true, At: time.Now(), Detail: "fake"}); err != nil {
		t.Fatal(err)
	}
	if got := printed(store); !strings.Contains(got, "Advisor in fleet Work: failed:") {
		t.Errorf("with a partial judge result = %q, want failed with the reason", got)
	}
	if err := store.Record("work", "claude", "2.1.300", capabilities.JudgeNoNetwork, capabilities.Result{Passed: true, At: time.Now(), Detail: "fake"}); err != nil {
		t.Fatal(err)
	}
	if got := printed(store); !strings.Contains(got, "passed: the fleet's judge harness is claude") {
		t.Errorf("with a proven judge harness = %q, want passed naming claude", got)
	}
}

func TestSetupProbePrintsTheAdvisorOnceAfterEveryHarnessOfTheFleet(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":"/nonexistent/claude"},"codex":{"executable":"/nonexistent/codex"}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := probeFleets(dir, IO{Out: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if n := strings.Count(got, "Advisor in fleet Work: not checked"); n != 1 {
		t.Errorf("fleet advisor lines = %d in %q, want 1", n, got)
	}
	if strings.Contains(got, "  Advisor:") {
		t.Errorf("output %q holds a per-harness Advisor line", got)
	}
	last := strings.LastIndex(got, "Probing ")
	if strings.Count(got, "Probing ") != 2 || strings.Index(got, "Advisor in fleet") < last {
		t.Errorf("output %q must print the advisor after both harnesses are probed", got)
	}
}

func TestSetupNamesTheLoginCommandWhenAClaudeProbeFindsItSignedOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the login hint is written as a POSIX shell command")
	}
	pinLoginGOOS(t, "darwin")
	home := t.TempDir()
	testexe.SetHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	signedOut := []probes.Line{{Label: "Pre-tool guard hook", Status: capabilities.Failed, Detail: "claude failed: Not logged in · Please run /login"}}

	got := loginHint(config.Harness{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}}, signedOut)
	if !strings.Contains(got, "CLAUDE_CONFIG_DIR=~/.claude claude") || !strings.Contains(got, "apart from the one claude uses when the variable is unset") {
		t.Errorf("hint for ~/.claude = %q, want the login command and the note on the unset default", got)
	}
	got = loginHint(config.Harness{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude-work")}}, signedOut)
	if !strings.Contains(got, "CLAUDE_CONFIG_DIR=~/.claude-work claude") || strings.Contains(got, "unset") {
		t.Errorf("hint for ~/.claude-work = %q, want the login command alone", got)
	}
	passed := []probes.Line{{Label: "No tools", Status: capabilities.Passed}}
	if got := loginHint(config.Harness{Name: "claude"}, passed); got != "" {
		t.Errorf("hint with no signed-out probe = %q, want none", got)
	}
	if got := loginHint(config.Harness{Name: "codex"}, signedOut); got != "" {
		t.Errorf("hint for codex = %q, want none", got)
	}
}

func TestSetupNamesAPlainClaudeLoginForASignedOutDockWithNoConfigDir(t *testing.T) {
	pinLoginGOOS(t, "darwin")
	home := t.TempDir()
	testexe.SetHome(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	signedOut := []probes.Line{{Label: "No tools", Status: capabilities.Failed, Detail: "claude error: Not logged in · Please run /login"}}

	got := loginHint(config.Harness{Name: "claude"}, signedOut)
	if !strings.Contains(got, "Run `claude`, type /login") || strings.Contains(got, "CLAUDE_CONFIG_DIR") {
		t.Errorf("hint with CLAUDE_CONFIG_DIR unset = %q, want plain claude and no note on the variable", got)
	}

	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	got = loginHint(config.Harness{Name: "claude"}, signedOut)
	if !strings.Contains(filepath.ToSlash(got), "CLAUDE_CONFIG_DIR=~/.claude claude") || !strings.Contains(got, "apart from the one claude uses when the variable is unset") {
		t.Errorf("hint with ~/.claude set in Admiral's own env = %q, want the explicit login and the note", got)
	}
	got = loginHint(config.Harness{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": ""}}, signedOut)
	if !strings.Contains(got, "Run `claude`, type /login") {
		t.Errorf("hint for a dock that blanks CLAUDE_CONFIG_DIR = %q, want plain claude", got)
	}
}

func TestSetupSpellsOutADocksOwnHomeInTheLoginCommand(t *testing.T) {
	pinLoginGOOS(t, "darwin")
	testexe.SetHome(t, t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	dockHome := t.TempDir()
	signedOut := []probes.Line{{Label: "No tools", Status: capabilities.Failed, Detail: "claude error: Not logged in · Please run /login"}}

	got := loginHint(config.Harness{Name: "claude", Env: map[string]string{"HOME": dockHome}}, signedOut)
	if want := "Run `HOME=" + dockHome + " claude`"; !strings.Contains(got, want) || strings.Contains(got, "CLAUDE_CONFIG_DIR") {
		t.Errorf("hint for a dock with its own HOME = %q, want %q", got, want)
	}
	got = loginHint(config.Harness{Name: "claude", Env: map[string]string{"HOME": dockHome, "CLAUDE_CONFIG_DIR": "~/.claude"}}, signedOut)
	want := "Run `HOME=" + dockHome + " CLAUDE_CONFIG_DIR=" + filepath.Join(dockHome, ".claude") + " claude`"
	if !strings.Contains(got, want) || !strings.Contains(got, "apart from the one claude uses when the variable is unset") {
		t.Errorf("hint for ~/.claude under a dock's HOME = %q, want %q and the note", got, want)
	}
}

// signedOutClaude answers --version, then answers every probe the way a signed-out Claude Code does.
const signedOutClaude = `#!/bin/sh
if [ "$1" = "--version" ]; then echo "2.1.300 (fake)"; exit 0; fi
echo '{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}'
exit 1
`

func TestSetupProbePrintsTheLoginHintForASignedOutClaudeDock(t *testing.T) {
	testexe.SetHome(t, t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	dir := t.TempDir()
	exe := filepath.Join(t.TempDir(), "claude")
	testexe.Write(t, exe, signedOutClaude)
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":` + strconv.Quote(exe) + `}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := probeFleets(dir, IO{Out: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if n := strings.Count(got, "Claude Code is not logged in for this fleet. Run `claude`, type /login"); n != 1 {
		t.Errorf("login hints = %d in %q, want 1 naming plain claude", n, got)
	}
	if i := strings.Index(got, "not logged in for this fleet"); i < strings.LastIndex(got, "Not logged in ·") || i > strings.Index(got, "Advisor in fleet") {
		t.Errorf("output %q must print the hint after the harness's probe lines and before the advisor", got)
	}
}

// pinLoginGOOS makes loginHint read the hint of goos for the rest of the test.
func pinLoginGOOS(t *testing.T, goos string) {
	t.Helper()
	prev := loginGOOS
	loginGOOS = goos
	t.Cleanup(func() { loginGOOS = prev })
}

func TestLoginHintDropsTheKeychainNoteOnLinux(t *testing.T) {
	home := t.TempDir()
	testexe.SetHome(t, home)
	signedOut := []probes.Line{{Status: capabilities.Failed, Detail: "Not logged in"}}
	h := config.Harness{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}}
	for goos, wantNote := range map[string]bool{"darwin": true, "linux": false} {
		prev := loginGOOS
		loginGOOS = goos
		got := loginHint(h, signedOut)
		loginGOOS = prev
		if has := strings.Contains(got, "has its own login"); has != wantNote {
			t.Errorf("%s: note present = %v, want %v\n%s", goos, has, wantNote, got)
		}
	}
}

func TestSetupNotesACopilotThatIsASnapBeforeItsProbeResults(t *testing.T) {
	testexe.SetHome(t, t.TempDir())
	// The real layout: <root>/bin/copilot links to a program outside the root.
	snapRoot, outside := realDir(t), t.TempDir()
	target := filepath.Join(outside, "snap")
	testexe.Write(t, target, "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 1.0.0; exit 0; fi\nexit 1\n")
	if err := os.MkdirAll(filepath.Join(snapRoot, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(snapRoot, "bin", "copilot")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	pg, ps := hostGOOS, hostSnapRoot
	defer func() { hostGOOS, hostSnapRoot = pg, ps }()
	hostGOOS, hostSnapRoot = "linux", snapRoot+"/"

	dir := t.TempDir()
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","copilot":{"executable":` + strconv.Quote(link) + `}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := probeFleets(dir, IO{Out: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	header := strings.Index(got, "Probing copilot in fleet Work")
	warn := strings.Index(got, "  warning: copilot is installed as a snap")
	first := strings.Index(got, "  version ")
	if header < 0 || warn < header || first < warn {
		t.Errorf("output %q must print the snap warning after the Probing line and before the probe results", got)
	}
}

func TestSetupNotesAClaudeSandboxThatCannotStartOnceBeforeTheProbeResults(t *testing.T) {
	testexe.SetHome(t, t.TempDir())
	exe := filepath.Join(t.TempDir(), "claude")
	testexe.Write(t, exe, signedOutClaude)
	pg, pl, pr := hostGOOS, doctorLookPath, hostRun
	t.Cleanup(func() { hostGOOS, doctorLookPath, hostRun = pg, pl, pr })
	hostGOOS = "linux"
	doctorLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	nested := 0
	hostRun = func(ctx context.Context, name string, args ...string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "--map-root-user") {
			nested++
		}
		return failingBox(ctx, name, args...)
	}

	dir := t.TempDir()
	cfg := `{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":` + strconv.Quote(exe) + `}},"play":{"name":"Play","claude":{"executable":` + strconv.Quote(exe) + `}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := probeFleets(dir, IO{Out: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	header := strings.Index(got, "Probing claude in fleet")
	warn := strings.Index(got, "  warning: Claude's sandbox can't start")
	first := strings.Index(got, "  version ")
	if header < 0 || warn < header || first < warn {
		t.Errorf("output %q must print the sandbox warning after the Probing line and before the probe results", got)
	}
	if nested != 1 {
		t.Errorf("the nested check ran %d times, want once for the whole setup run", nested)
	}
	if n := strings.Count(got, "Claude's sandbox can't start"); n != 1 {
		t.Errorf("sandbox warning printed %d times in %q, want once for the machine", n, got)
	}
}
