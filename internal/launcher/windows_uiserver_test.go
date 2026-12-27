package launcher

import (
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestOnWindowsACopilotShipAndBoatRunWithoutAUIServer(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	r.l.GOOS = "windows"
	var ship *Launched
	for _, resume := range []string{"", "0f8fad5b-d9cb-469f-a165-70867728950e"} {
		out, err := r.l.Launch(Request{Fleet: "work", Harness: "copilot", Dir: r.work, Skill: Skill{Kind: "none"}, ResumeConversation: resume})
		if err != nil {
			t.Fatalf("Launch resuming %q: %v", resume, err)
		}
		r.recorded(t, "copilot")
		cmd, err := r.l.server().ReadPaneStartCommand(t.Context(), "="+out.Session+":")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(cmd, "--ui-server") || strings.Contains(cmd, "--port") {
			t.Errorf("a ship resuming %q ran %s, want no server", resume, cmd)
		}
		ship = out
	}
	b := r.copilotBoat(t, ship.Session, "one")
	wantNoServerAdded(t, "a boat", b.argv)
	// The session is still named, so the boat's transcript is still observed.
	r.wantBound(t, ship.Session, "one", b.transcript, r.wantSession(t, "a boat", b))
}

func TestOnWindowsACopilotIsNotProbedForAUIServer(t *testing.T) {
	t.Parallel()
	bin, log := fakeCopilot(t, t.TempDir(), "GitHub Copilot CLI 1.0.109", 0)
	if got := uiServerLaunchFlags(Request{Harness: "copilot"}, config.Harness{}, bin, "windows"); got != nil {
		t.Errorf("flags on Windows = %q, want none", got)
	}
	if runs := gateRuns(t, log); len(runs) != 0 {
		t.Errorf("the binary ran %q, want no probe", runs)
	}
}

func TestOnWindowsACopilotShipWhoseArgsStartAServerIsRefused(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	for _, flag := range []string{"--ui-server", "--server", "--headless", "--acp"} {
		for _, arg := range []string{flag, flag + "=1"} {
			for _, from := range []struct {
				name        string
				dock, extra []string
			}{{"the dock", []string{arg}, nil}, {"the order", nil, []string{arg}}} {
				cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
					Harnesses: []config.Harness{{Name: "copilot", Executable: testexe.Program(), Found: true, Args: from.dock}}}}}
				req := Request{Fleet: "work", Harness: "copilot", Dir: work, Skill: Skill{Kind: "none"}, ExtraArgs: from.extra}
				if _, err := checkSpec(cfg, t.TempDir(), req, "windows"); err == nil || !strings.Contains(err.Msg, `"`+arg+`"`) {
					t.Errorf("%s from %s on Windows = %v, want a refusal naming it", arg, from.name, err)
				}
				// --acp is refused on an order everywhere, for its own reason.
				if _, err := checkSpec(cfg, t.TempDir(), req, "darwin"); err != nil && flag != "--acp" {
					t.Errorf("%s from %s on a Mac = %v, want it accepted", arg, from.name, err)
				}
			}
		}
	}
	// Copilot could still read what follows --.
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "copilot", Executable: testexe.Program(), Found: true, Args: []string{"--", "--ui-server"}}}}}}
	if _, err := checkSpec(cfg, t.TempDir(), Request{Fleet: "work", Harness: "copilot", Dir: work, Skill: Skill{Kind: "none"}}, "windows"); err == nil {
		t.Error("--ui-server after -- was accepted, want it refused")
	}
}

func TestOnWindowsACopilotBoatWhoseArgsStartAServerIsRefused(t *testing.T) {
	t.Parallel()
	r := uiServerRig(t, 0)
	r.l.GOOS = "windows"
	ship := r.shipOn(t, "copilot")
	for _, c := range []boatArgs{
		{"--headless=1", []string{"--headless=1"}, nil},
		{"--ui-server", nil, []string{"--ui-server"}},
	} {
		r.l.Config().Fleets[0].Harnesses[2].Args = c.dock
		given := append(slices.Clone(c.dock), c.extra...)
		err := r.l.LaunchCrew(CrewRequest{Session: ship.Session, Name: "boat", Harness: "copilot", Dir: r.work, Args: c.extra})
		if err == nil || !strings.Contains(err.Error(), `"`+given[0]+`"`) {
			t.Errorf("LaunchCrew with %q = %v, want a refusal naming it", given, err)
		}
	}
}
