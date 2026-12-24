package launcher

// Starting a Copilot crew boat behind its own --ui-server, on a session Admiral named.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// uiServerRig is a crewDirRig whose Copilot answers the --ui-server --version check with gateExit.
func uiServerRig(t *testing.T, gateExit int) *crewDirRig {
	t.Helper()
	r := newCrewDirRig(t, nil)
	exe := filepath.Join(t.TempDir(), "copilot")
	testexe.Write(t, exe, "#!/bin/sh\n"+
		"if [ \"$1\" = --ui-server ] && [ \"$4\" = --version ]; then exit "+strconv.Itoa(gateExit)+"; fi\n"+
		"[ -n \"$REC_FILE\" ] || exit 1\nprintf '%s\\0' \"$@\" > \"$REC_FILE.argv\"\nenv > \"$REC_FILE.tmp\" && mv \"$REC_FILE.tmp\" \"$REC_FILE\"\nexec sleep 300\n")
	r.l.Config().Fleets[0].Harnesses[2].Executable = exe
	return r
}

func (r *crewDirRig) shipOn(t *testing.T, harness string) *Launched {
	t.Helper()
	out, err := r.l.Launch(Request{Fleet: "work", Harness: harness, Dir: r.work, Skill: Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	r.recorded(t, harness)
	return out
}

type launchedBoat struct {
	argv          []string
	env           map[string]string
	transcript    string // the boat pane's @admiral-transcript
	before, after time.Time
}

// copilotBoat launches a boat with the given --arg list, on the dock args the rig holds now.
func (r *crewDirRig) copilotBoat(t *testing.T, session, name string, extra ...string) launchedBoat {
	t.Helper()
	b := launchedBoat{before: time.Now()}
	if err := r.l.LaunchCrew(CrewRequest{Session: session, Name: name, Harness: "copilot", Dir: r.work, Prompt: "go", Args: extra}); err != nil {
		t.Fatalf("LaunchCrew %s: %v", name, err)
	}
	b.after = time.Now()
	b.env = r.recorded(t, "copilot")
	raw, err := os.ReadFile(filepath.Join(r.rec, "copilot.argv"))
	if err != nil {
		t.Fatal(err)
	}
	b.argv = strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	b.transcript = boatOption(t, r.l, session, name, "transcript")
	return b
}

func count(args []string, flag string) int {
	n := 0
	for _, a := range args {
		if name, _, _ := strings.Cut(a, "="); name == flag {
			n++
		}
	}
	return n
}

var launchOption = regexp.MustCompile(`^(\d+) launch (.+)$`)

// wantSession checks the boat runs one session Admiral named and records it on its pane, and returns its id.
func (r *crewDirRig) wantSession(t *testing.T, name string, b launchedBoat) string {
	t.Helper()
	i := slices.Index(b.argv, "--session-id")
	if i < 0 || count(b.argv, "--session-id") != 1 || i+1 >= len(b.argv) || !uuidShape.MatchString(b.argv[i+1]) {
		t.Errorf("%s: argv %q, want one --session-id <version 4 uuid>", name, b.argv)
		return ""
	}
	id := b.argv[i+1]
	m := launchOption.FindStringSubmatch(b.transcript)
	want := filepath.Join(r.l.Config().Fleets[0].Harnesses[2].Env["COPILOT_HOME"], "session-state", id, "events.jsonl")
	if m == nil || m[2] != want {
		t.Errorf("%s: @admiral-transcript = %q, want \"<unix ns> launch %s\"", name, b.transcript, want)
		return id
	}
	if ns, err := strconv.ParseInt(m[1], 10, 64); err != nil || ns < b.before.UnixNano() || ns > b.after.UnixNano() {
		t.Errorf("%s: @admiral-transcript stamp %s, want the launch time in ns", name, m[1])
	}
	return id
}

// wantBound checks the boat pane's recorded transcript binds to the session its start command names.
func (r *crewDirRig) wantBound(t *testing.T, session, boat, transcript, id string) {
	t.Helper()
	cmd, err := r.l.server().ReadPaneStartCommand(context.Background(), "="+session+":"+boat)
	if err != nil {
		t.Fatal(err)
	}
	if _, got, ok := transcriptfs.BindFor("copilot", transcript, cmd); !ok || got != id {
		t.Errorf("%s: the transcript %q binds to %q (%t) under %q, want %s", boat, transcript, got, ok, cmd, id)
	}
}

// wantServer checks Admiral added --ui-server --port N ahead of the prompt, which stays last.
func wantServer(t *testing.T, name string, argv []string) {
	t.Helper()
	i := slices.Index(argv, "--ui-server")
	if i < 0 || i+2 >= len(argv)-1 || argv[i+1] != "--port" {
		t.Errorf("%s: argv %q, want --ui-server --port <n> before the prompt", name, argv)
		return
	}
	if port, err := strconv.Atoi(argv[i+2]); err != nil || port < 1 || port > 65535 {
		t.Errorf("%s: --port %q, want a port", name, argv[i+2])
	}
	if last := argv[len(argv)-1]; last != "--interactive=go" {
		t.Errorf("%s: last argument %q, want --interactive=go", name, last)
	}
}

// wantNoServerAdded checks argv holds no more --ui-server or --port than the dock and the caller gave.
func wantNoServerAdded(t *testing.T, name string, argv []string, given ...string) {
	t.Helper()
	for _, f := range []string{"--ui-server", "--port"} {
		if got, want := count(argv, f), count(given, f); got != want {
			t.Errorf("%s: argv %q holds %s %d times, want %d", name, argv, f, got, want)
		}
	}
}

func TestCopilotCrewBoatRunsBehindItsOwnUIServer(t *testing.T) {
	t.Parallel()
	for _, shipHarness := range []string{"claude", "copilot", "codex"} {
		t.Run("under a "+shipHarness+" ship", func(t *testing.T) {
			r := uiServerRig(t, 0)
			ship := r.shipOn(t, shipHarness)
			shipPane := "=" + ship.Session + ":"
			shipTranscript, err := r.l.server().ReadPaneOption(context.Background(), shipPane, "transcript")
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, name := range []string{"one", "two"} {
				b := r.copilotBoat(t, ship.Session, name)
				wantServer(t, name, b.argv)
				id := r.wantSession(t, name, b)
				r.wantBound(t, ship.Session, name, b.transcript, id)
				ids = append(ids, id)
			}
			if ids[0] != "" && ids[0] == ids[1] {
				t.Errorf("two boats share the session %s", ids[0])
			}
			after, err := r.l.server().ReadPaneOption(context.Background(), shipPane, "transcript")
			if err != nil || after != shipTranscript {
				t.Errorf("the ship's @admiral-transcript = %q, %v after its boats launched; want %q", after, err, shipTranscript)
			}
		})
	}
}

func TestOnlyCopilotBoatsGetAUIServerUnderACopilotShip(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	ship := r.shipOn(t, "copilot")
	for _, harness := range []string{"claude", "codex"} {
		name := "boat-" + harness
		launchBoat(t, r, ship.Session, name, harness)
		argv := r.argv(t, harness)
		for _, f := range []string{"--session-id", "--ui-server", "--port"} {
			if count(argv, f) != 0 {
				t.Errorf("a %s boat ran with %q, want no %s", harness, argv, f)
			}
		}
		if opt := boatOption(t, r.l, ship.Session, name, "transcript"); opt != "" {
			t.Errorf("a %s boat has @admiral-transcript = %q", harness, opt)
		}
	}
	b := r.copilotBoat(t, ship.Session, "boat-copilot")
	wantServer(t, "the copilot boat beside them", b.argv)
}

type boatArgs struct {
	name        string
	dock, extra []string
}

func TestCopilotCrewBoatWhoseArgsChooseAPortOrServerModeGetsNoServer(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	ship := r.shipOn(t, "claude")
	for i, c := range []boatArgs{
		{"--port as --arg", nil, []string{"--port", "9000"}},
		{"--port= in the dock", []string{"--port=9000"}, nil},
		{"--ui-server as --arg", nil, []string{"--ui-server"}},
		{"--server in the dock", []string{"--server"}, nil},
		{"--headless as --arg", nil, []string{"--headless"}},
		{"--stdio as --arg", nil, []string{"--stdio"}},
		{"--host= as --arg", nil, []string{"--host=0.0.0.0"}},
	} {
		r.l.Config().Fleets[0].Harnesses[2].Args = c.dock
		b := r.copilotBoat(t, ship.Session, "boat"+strconv.Itoa(i), c.extra...)
		wantNoServerAdded(t, c.name, b.argv, append(slices.Clone(c.dock), c.extra...)...)
		// As a ship: these choose no session, so Admiral still names one.
		r.wantBound(t, ship.Session, "boat"+strconv.Itoa(i), b.transcript, r.wantSession(t, c.name, b))
	}
}

func TestCopilotCrewBoatWhoseArgsChooseASessionGetsNothingAdded(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	ship := r.shipOn(t, "claude")
	control := r.copilotBoat(t, ship.Session, "control")
	wantServer(t, "a boat with no args of its own", control.argv)
	for i, c := range []boatArgs{
		{"--resume as --arg", nil, []string{"--resume", "abc1234"}},
		{"--resume= in the dock", []string{"--resume=abc1234"}, nil},
		{"-r as --arg", nil, []string{"-r", "abc1234"}},
		{"--session-id in the dock", []string{"--session-id", "x"}, nil},
		{"--continue as --arg", nil, []string{"--continue"}},
		{"--connect in the dock", []string{"--connect"}, nil},
	} {
		r.l.Config().Fleets[0].Harnesses[2].Args = c.dock
		b := r.copilotBoat(t, ship.Session, "boat"+strconv.Itoa(i), c.extra...)
		given := append(slices.Clone(c.dock), c.extra...)
		wantNoServerAdded(t, c.name, b.argv, given...)
		if got, want := count(b.argv, "--session-id"), count(given, "--session-id"); got != want {
			t.Errorf("%s: argv %q holds --session-id %d times, want %d", c.name, b.argv, got, want)
		}
		if b.transcript != "" {
			t.Errorf("%s: @admiral-transcript = %q, want none", c.name, b.transcript)
		}
	}
}

// A bare -- is refused as an --arg, so only the dock can put one in a boat's args.
func TestCopilotCrewBoatDockArgsAfterTheDashDashDoNotCount(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	ship := r.shipOn(t, "claude")
	for i, dock := range [][]string{{"--", "--port", "1"}, {"--", "--ui-server"}, {"--", "--resume", "x"}} {
		name := strings.Join(dock, " ")
		r.l.Config().Fleets[0].Harnesses[2].Args = dock
		b := r.copilotBoat(t, ship.Session, "boat"+strconv.Itoa(i))
		r.wantSession(t, name, b)
		// Admiral's own server flags, after the dock's.
		mine := slices.Clone(b.argv)
		if at := slices.Index(mine, "--"); at >= 0 {
			mine = slices.Delete(mine, at, at+len(dock))
		}
		wantServer(t, name, mine)
	}
}

func TestCopilotCrewBoatOnABinaryWithoutUIServerStillNamesItsSession(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 1)
	ship := r.shipOn(t, "claude")
	b := r.copilotBoat(t, ship.Session, "boat")
	wantNoServerAdded(t, "a binary that fails the check", b.argv)
	r.wantBound(t, ship.Session, "boat", b.transcript, r.wantSession(t, "a binary that fails the check", b))
}

// Not parallel: it sets HOME, where the boat's default Copilot home is.
func TestCopilotCrewBoatRecordsTheDefaultHomeWhenTheShipDocksIsCleared(t *testing.T) {
	home := t.TempDir()
	testexe.SetHome(t, home)
	r := uiServerRig(t, 0)
	docks := r.l.Config().Fleets[0].Harnesses
	docks[0].Env["COPILOT_HOME"] = t.TempDir()
	delete(docks[2].Env, "COPILOT_HOME")
	ship := r.shipOn(t, "claude")
	b := r.copilotBoat(t, ship.Session, "boat")
	if got, set := b.env["COPILOT_HOME"]; set {
		t.Fatalf("the boat ran with COPILOT_HOME=%q, want none", got)
	}
	want := filepath.Join(home, ".copilot", "session-state") + string(filepath.Separator)
	if m := launchOption.FindStringSubmatch(b.transcript); m == nil || !strings.HasPrefix(m[2], want) {
		t.Errorf("@admiral-transcript = %q, want a path under %s", b.transcript, want)
	}
}

// Not parallel: the ship's launcher and the boat's caller differ only in this process's environment.
func TestCopilotCrewBoatRecordsTheHomeItsShipSessionGivesIt(t *testing.T) {
	r := uiServerRig(t, 0)
	delete(r.l.Config().Fleets[0].Harnesses[2].Env, "COPILOT_HOME")
	shipHome, callerHome := t.TempDir(), t.TempDir()
	t.Setenv("COPILOT_HOME", shipHome)
	ship := r.shipOn(t, "claude")
	t.Setenv("COPILOT_HOME", callerHome)
	b := r.copilotBoat(t, ship.Session, "boat")
	if got := b.env["COPILOT_HOME"]; got != shipHome {
		t.Fatalf("the boat ran with COPILOT_HOME=%q, want the ship session's %q", got, shipHome)
	}
	i := slices.Index(b.argv, "--session-id")
	if i < 0 || i+1 >= len(b.argv) {
		t.Fatalf("argv %q, want --session-id", b.argv)
	}
	want := filepath.Join(shipHome, "session-state", b.argv[i+1], "events.jsonl")
	if m := launchOption.FindStringSubmatch(b.transcript); m == nil || m[2] != want {
		t.Errorf("@admiral-transcript = %q, want \"<unix ns> launch %s\"", b.transcript, want)
	}
}
