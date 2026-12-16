package launcher

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// installFakeWrapper puts a script where the launcher expects the admiral binary: it records its
// arguments, one per NUL-ended entry, and stays up like the wrapper would.
func installFakeWrapper(t *testing.T, home string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(home, "wrapper-argv")
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + out + ".part\nmv " + out + ".part " + out + "\nsleep 30\n"
	testexe.Write(t, filepath.Join(home, "bin", "admiral"), script)
	return out
}

// installPassThroughWrapper stands in for `admiral codex-pane --socket S -- <exe> <args…>` by
// running <exe> <args…>, so a test that reads the harness's own argv still sees it.
func installPassThroughWrapper(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(home, "bin", "admiral"), "#!/bin/sh\nshift 4\nexec \"$@\"\n")
}

func readNul(t *testing.T, path string) []string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil {
			return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		}
	}
	t.Fatalf("%s never appeared", path)
	return nil
}

var socketShape = regexp.MustCompile(fmt.Sprintf(`^/tmp/admiral-%d/[0-9a-f]+\.sock$`, os.Getuid()))

func TestCodexShipRunsBehindThePaneWrapper(t *testing.T) {
	t.Parallel()
	l, work, harnessArgv := recordingLauncher(t, "codex")
	wrapperArgv := installFakeWrapper(t, l.Home)
	out, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}, Text: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	_ = harnessArgv
	got := readNul(t, wrapperArgv)
	if len(got) < 5 || got[0] != "codex-pane" || got[1] != "--socket" || got[3] != "--" {
		t.Fatalf("the pane ran admiral with %q, want codex-pane --socket <path> -- <exe> <args…>", got)
	}
	sock := got[2]
	if !socketShape.MatchString(sock) || len(sock) >= 104 {
		t.Errorf("socket %q, want /tmp/admiral-<uid>/<hash>.sock under 104 bytes", sock)
	}
	if exe := got[4]; filepath.Base(exe) != "harness" {
		t.Errorf("the wrapper was given %q as the exe, want the dock's", exe)
	}
	if !slices.Contains(got[5:], "-c") || got[len(got)-1] != "do it"+messageSection {
		t.Errorf("the dock exe's args %q lost the hook flags or the prompt", got[5:])
	}
	ctx := context.Background()
	pane := "=" + out.Session + ":"
	if opt, err := l.server().ReadPaneOption(ctx, pane, "codex-socket"); err != nil || opt != sock {
		t.Errorf("@admiral-codex-socket = %q, %v; want %q", opt, err, sock)
	}
	if cmd, err := l.server().ReadPaneStartCommand(ctx, pane); err != nil || !strings.Contains(cmd, sock) || !strings.Contains(cmd, filepath.Join(l.Home, "bin", "admiral")) {
		t.Errorf("pane_start_command = %q, %v; want it to name the wrapper binary and the socket", cmd, err)
	}
}

func TestEachCodexShipGetsItsOwnSocket(t *testing.T) {
	t.Parallel()
	l, work, _ := recordingLauncher(t, "codex")
	wrapperArgv := installFakeWrapper(t, l.Home)
	var socks []string
	for range 2 {
		if _, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}}); err != nil {
			t.Fatal(err)
		}
		socks = append(socks, readNul(t, wrapperArgv)[2])
		if err := os.Remove(wrapperArgv); err != nil {
			t.Fatal(err)
		}
	}
	if socks[0] == socks[1] {
		t.Errorf("two ships share the socket %s", socks[0])
	}
}

func TestClaudeAndCopilotShipsAreNotWrapped(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "copilot"} {
		t.Run(harness, func(t *testing.T) {
			l, work, argv := recordingLauncher(t, harness)
			installFakeWrapper(t, l.Home)
			out, err := l.Launch(Request{Fleet: "work", Harness: harness, Dir: work, Skill: Skill{Kind: "none"}})
			if err != nil {
				t.Fatal(err)
			}
			if got := argv(); slices.Contains(got, "codex-pane") || slices.Contains(got, "--remote") {
				t.Errorf("a %s ship ran with %q", harness, got)
			}
			if opt, _ := l.server().ReadPaneOption(context.Background(), "="+out.Session+":", "codex-socket"); opt != "" {
				t.Errorf("a %s ship has @admiral-codex-socket = %q", harness, opt)
			}
		})
	}
}

// boatOption reads an option of a crew boat's pane, failing if there is no such pane.
func boatOption(t *testing.T, l *Launcher, session, boat, name string) string {
	t.Helper()
	pane := "=" + session + ":" + boat
	if cmd, err := l.server().ReadPaneStartCommand(context.Background(), pane); err != nil || cmd == "" {
		t.Fatalf("no pane for the boat %s: %q, %v", boat, cmd, err)
	}
	v, err := l.server().ReadPaneOption(context.Background(), pane, name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func launchBoat(t *testing.T, r *crewDirRig, session, name, harness string) {
	t.Helper()
	if err := r.l.LaunchCrew(CrewRequest{Session: session, Name: name, Harness: harness, Dir: r.work, Prompt: "go"}); err != nil {
		t.Fatalf("LaunchCrew %s on %s: %v", name, harness, err)
	}
}

func TestCodexCrewBoatRunsBehindThePaneWrapper(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	wrapperArgv := installFakeWrapper(t, r.home)
	ship := r.launch(t)
	r.recorded(t, "claude")
	launchBoat(t, r, ship.Session, "boat", "codex")
	sock := boatOption(t, r.l, ship.Session, "boat", "codex-socket")
	if !socketShape.MatchString(sock) || len(sock) >= 104 {
		t.Fatalf("the boat pane's @admiral-codex-socket = %q, want /tmp/admiral-<uid>/<hash>.sock under 104 bytes", sock)
	}
	got := readNul(t, wrapperArgv)
	if len(got) < 5 || got[0] != "codex-pane" || got[1] != "--socket" || got[2] != sock || got[3] != "--" {
		t.Fatalf("the boat ran admiral with %q, want codex-pane --socket %s -- <exe> <args…>", got, sock)
	}
	if want := r.l.Config().Fleets[0].Harnesses[1].Executable; got[4] != want {
		t.Errorf("the wrapper was given %q as the exe, want the dock's %q", got[4], want)
	}
	if !slices.Contains(got[5:], "-c") || !slices.Equal(got[len(got)-2:], []string{"--", "go"}) {
		t.Errorf("the dock exe's args %q lost the hook flags or the prompt", got[5:])
	}
	pane := "=" + ship.Session + ":boat"
	if cmd, err := r.l.server().ReadPaneStartCommand(context.Background(), pane); err != nil || !strings.Contains(cmd, sock) || !strings.Contains(cmd, filepath.Join(r.home, "bin", "admiral")) {
		t.Errorf("pane_start_command = %q, %v; want it to name the wrapper binary and the socket", cmd, err)
	}
	if opt, err := r.l.server().ReadPaneOption(context.Background(), "="+ship.Session+":", "codex-socket"); err != nil || opt != "" {
		t.Errorf("the ship's pane has @admiral-codex-socket = %q, %v; want the boat's on its own pane only", opt, err)
	}
}

func TestEachCodexCrewBoatGetsItsOwnSocket(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	wrapperArgv := installFakeWrapper(t, r.home)
	ship := r.launch(t)
	r.recorded(t, "claude")
	var socks []string
	for _, name := range []string{"one", "two"} {
		launchBoat(t, r, ship.Session, name, "codex")
		sock := boatOption(t, r.l, ship.Session, name, "codex-socket")
		if sock == "" {
			t.Fatalf("the boat %s has no @admiral-codex-socket", name)
		}
		if got := readNul(t, wrapperArgv); len(got) < 3 || got[2] != sock {
			t.Fatalf("the boat %s ran admiral with %q, want its own socket %s", name, got, sock)
		}
		socks = append(socks, sock)
		if err := os.Remove(wrapperArgv); err != nil {
			t.Fatal(err)
		}
	}
	if socks[0] == socks[1] {
		t.Errorf("two boats share the socket %s", socks[0])
	}
}

func TestCodexCrewBoatWithDockArgsThatWouldBreakTheWrapperIsRefused(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--remote", "unix:///x"}, {"--remote=unix:///x"}, {"app-server"}, {"exec"}, {"--"},
		{"-c", "hooks.Stop=[]"}, {"--config", "hooks.x=1"}, {"--config=hooks.x=1"}, {"-chooks.x=1"}, {"--disable", "hooks"}, {"-c", "features.codex_hooks=false"}, {"-c", ` "hooks" . x=1`},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := newCrewDirRig(t, nil)
			ship := r.launch(t)
			r.recorded(t, "claude")
			r.l.Config().Fleets[0].Harnesses[1].Args = append([]string{"--model", "x"}, args...)
			err := r.l.LaunchCrew(CrewRequest{Session: ship.Session, Name: "boat", Harness: "codex", Dir: r.work, Prompt: "go"})
			if err == nil || !strings.Contains(err.Error(), "the codex dock of fleet") || !strings.Contains(err.Error(), args[0]) || strings.Contains(err.Error(), "--arg") {
				t.Errorf("LaunchCrew = %v, want a refusal worded for the dock that names %q", err, args[0])
			}
			got, rerr := r.l.Ops.ReadSession(context.Background(), ship.Session)
			if rerr != nil || len(got.Crew) != 0 {
				t.Errorf("a refused boat left crew behind: %v, %v", got.Crew, rerr)
			}
		})
	}
}

func TestOnlyCodexBoatsAreWrappedUnderACodexShip(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	ship, err := r.l.Launch(Request{Fleet: "work", Harness: "codex", Dir: r.work, Skill: Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	r.recorded(t, "codex")
	ctx := context.Background()
	shipPane := "=" + ship.Session + ":"
	shipSock, err := r.l.server().ReadPaneOption(ctx, shipPane, "codex-socket")
	if err != nil || !socketShape.MatchString(shipSock) {
		t.Fatalf("the ship's @admiral-codex-socket = %q, %v", shipSock, err)
	}
	for _, harness := range []string{"claude", "copilot"} {
		name := "boat-" + harness
		launchBoat(t, r, ship.Session, name, harness)
		r.recorded(t, harness)
		cmd, err := r.l.server().ReadPaneStartCommand(ctx, "="+ship.Session+":"+name)
		if err != nil || cmd == "" || strings.Contains(cmd, "codex-pane") || strings.Contains(cmd, filepath.Join(r.home, "bin", "admiral")) {
			t.Errorf("a %s boat's pane_start_command = %q, %v; want it unwrapped", harness, cmd, err)
		}
		// An unset pane option reads through to the window and session, never to the ship's pane.
		if opt := boatOption(t, r.l, ship.Session, name, "codex-socket"); opt != "" {
			t.Errorf("a %s boat has @admiral-codex-socket = %q", harness, opt)
		}
	}
	launchBoat(t, r, ship.Session, "boat-codex", "codex")
	r.recorded(t, "codex")
	if after, err := r.l.server().ReadPaneOption(ctx, shipPane, "codex-socket"); err != nil || after != shipSock {
		t.Errorf("the ship's @admiral-codex-socket = %q, %v after its boats launched; want %q", after, err, shipSock)
	}
}

func TestCodexCrewBoatHarnessKeepsItsArgsAndClearedEnv(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, nil)
	r.l.Config().Fleets[0].Harnesses[0].Env["SHIP_ONLY"] = "from-the-ship-dock"
	ship := r.launch(t)
	cleared := []string{"SHIP_ONLY", "ADMIRAL_SHIP", "ADMIRAL_REPORT", "ADMIRAL_INBOX"}
	shipEnv := r.recorded(t, "claude")
	for _, k := range cleared {
		if shipEnv[k] == "" {
			t.Fatalf("the ship has no %s, so its absence from the boat would show nothing", k)
		}
	}
	launchBoat(t, r, ship.Session, "boat", "codex")
	env := r.recorded(t, "codex")
	for _, k := range cleared {
		if v, ok := env[k]; ok {
			t.Errorf("the boat's harness has %s = %q, want it cleared", k, v)
		}
	}
	argv := readNul(t, filepath.Join(r.rec, "codex.argv"))
	if argv[0] == "codex-pane" || !slices.Contains(argv, "-c") || !slices.Equal(argv[len(argv)-2:], []string{"--", "go"}) {
		t.Errorf("the boat's harness got %q, want its hook flags and the prompt", argv)
	}
}

func TestCodexDockArgsThatWouldBreakTheWrapperAreRefusedBeforeLaunch(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--remote", "unix:///x"}, {"--remote=unix:///x"}, {"app-server"}, {"exec"}, {"--"},
		{"-c", "hooks.Stop=[]"}, {"--config", "hooks.x=1"}, {"--config=hooks.x=1"}, {"-chooks.x=1"}, {"--disable", "hooks"}, {"-c", "features.codex_hooks=false"}, {"-c", ` "hooks" . x=1`},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			l, work, _ := recordingLauncher(t, "codex")
			installFakeWrapper(t, l.Home)
			l.Config().Fleets[0].Harnesses[0].Args = append([]string{"--model", "x"}, args...)
			_, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}})
			le, ok := err.(*Error)
			if !ok || le.Status != 400 || !strings.Contains(le.Msg, "the codex dock of fleet") || !strings.Contains(le.Msg, "in its args, which Admiral refuses because") || strings.Contains(le.Msg, "--arg") {
				t.Fatalf("Launch = %v, want a 400 worded for the dock", err)
			}
			if rows, _ := l.server().SessionRows(); len(rows) != 0 {
				t.Errorf("a refused launch left sessions behind: %v", rows)
			}
		})
	}
}

func TestCodexDockProfilesAndFeaturesStillLaunch(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-p", "work"}, {"--profile=work"}, {"-c", "profile=work"}, {"-c", "features.web_search=true"}, {"--enable", "x"}, {"--disable", "web_search"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			l, work, _ := recordingLauncher(t, "codex")
			ran := installFakeWrapper(t, l.Home)
			l.Config().Fleets[0].Harnesses[0].Args = args
			if _, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}}); err != nil {
				t.Fatalf("Launch = %v, want the dock's args let through", err)
			}
			// The wrapper is still starting in tmux when Launch returns; the test's temp dirs go only once it has run.
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(ran); err == nil {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the wrapper never started")
				}
			}
		})
	}
}
