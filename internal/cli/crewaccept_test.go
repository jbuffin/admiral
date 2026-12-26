// An unattended crew boat on a fleet without acceptance is refused and leaves an Inbox item.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jbuffin/admiral/internal/computer"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// TestMain pins the platform: Linux has no risk lists, so nothing could be accepted there.
func TestMain(m *testing.M) {
	if server := os.Getenv("ADMIRAL_FAKE_GH"); server != "" && strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "gh" {
		os.Exit(runFakeGH(server))
	}
	if os.Getenv(paneStandIn) != "" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	autopilotgate.SetPlatform("darwin")
	computer.SetGOOS("darwin")
	// No test may start the engineer's real bubblewrap through doctor or setup.
	hostRun = func(context.Context, string, ...string) (string, error) { return "", nil }
	hostReadFile = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	os.Exit(m.Run())
}

var macOrDarwin = regexp.MustCompile(`\b(mac|darwin)\b`)

type acceptRig struct{ home, tmux, sock string }

// newAcceptRig is an autopilot Claude ship, in a fleet with all three docks, a proven advisor and nothing accepted.
func newAcceptRig(t *testing.T) *acceptRig {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := sessionhost.FindTmux()
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir := tmuxtest.Dir(t, "ca")
	r := &acceptRig{home: dir, tmux: tmux, sock: filepath.Join(dir, "tmux.sock")}
	exe := filepath.Join(dir, "harness")
	testexe.Write(t, exe, "#!/bin/sh\nexec cat\n")
	dock := `{"executable":"` + exe + `"}`
	cfg := `{"version":1,"fleets":{"harbor":{"name":"Harbor","claude":` + dock + `,"codex":` + dock + `,"copilot":` + dock + `}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	store, now := capabilities.Open(dir), time.Now()
	if err := store.RecordVersion("harbor", "claude", "2.1.300", now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []capabilities.ID{capabilities.JudgeNoTools, capabilities.JudgeNoNetwork} {
		if err := store.Record("harbor", "claude", "2.1.300", id, capabilities.Result{Passed: true, At: now}); err != nil {
			t.Fatal(err)
		}
	}
	spec := sessionhost.SessionSpec{Name: "alpha", Dir: dir, Argv: []string{"cat"}, Anchor: true,
		Options: [][2]string{{"name", "alpha"}, {"fleet", "harbor"}, {"harness", "claude"}, {"dir", dir}}}
	if err := sessionhost.NewServer(tmux, r.sock).StartSession(spec); err != nil {
		t.Fatal(err)
	}
	testexe.SetHome(t, t.TempDir())
	t.Setenv("ADMIRAL_HOME", dir)
	t.Setenv("ADMIRAL_SHIP", "alpha")
	t.Setenv("ADMIRAL_AUTOPILOT", "1")
	for _, name := range []string{"ADMIRAL_REPORT", "ADMIRAL_SESSION_HOST", launcher.ScoutEnv, "TMUX", "TMUX_PANE"} {
		t.Setenv(name, "")
	}
	return r
}

func (r *acceptRig) launch(name, harness string) error {
	var out, errOut bytes.Buffer
	return Crew([]string{"launch", "--name", name, "--harness", harness, "--dir", r.home, "--", "hello"}, IO{Out: &out, Err: &errOut})
}

func (r *acceptRig) boats(t *testing.T) []sessionhost.Crew {
	t.Helper()
	boats, err := sessionhost.ReadCrew(r.tmux, r.sock, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	return boats
}

// wantAcceptanceRefusal checks the launch failed with exit code 1, naming the missing acceptance and telling the lead to stop.
func wantAcceptanceRefusal(t *testing.T, err error, harness string) {
	t.Helper()
	if err == nil {
		t.Fatalf("crew launch of a %s boat = nil, want a refusal", harness)
	}
	var usage *UsageError
	var exit *ExitError
	if errors.As(err, &usage) || (errors.As(err, &exit) && exit.Code != 1) {
		t.Errorf("refusal %v does not exit 1", err)
	}
	msg := strings.ToLower(err.Error())
	if !macOrDarwin.MatchString(msg) {
		t.Errorf("refusal %q does not name the platform", err)
	}
	for _, want := range []string{"harbor", harness, "stop", "say why", "relaunch", "another harness", "without autopilot"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q does not say %q", err, want)
		}
	}
	if strings.Contains(msg, "proven") {
		t.Errorf("refusal %q talks of proven guards, want the missing acceptance", err)
	}
}

// wantItems checks the Inbox holds exactly one risk-unaccepted item for each of the harnesses and no other.
func (r *acceptRig) wantItems(t *testing.T, harnesses ...string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(r.home, "inbox", inbox.AdmiralSession, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var it struct {
			Kind string               `json:"kind"`
			Body string               `json:"body"`
			Risk inbox.RiskUnaccepted `json:"risk_unaccepted"`
		}
		if err := json.Unmarshal(raw, &it); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if it.Kind != inbox.KindRiskUnaccepted {
			continue
		}
		got = append(got, it.Risk.Harness)
		if it.Risk.Fleet != "harbor" || it.Risk.Platform != "darwin" || !strings.Contains(it.Risk.What, "crew boat") {
			t.Errorf("item = %+v, want fleet harbor, platform darwin and a crew boat", it.Risk)
		}
		if !strings.Contains(strings.ToLower(it.Body), it.Risk.Harness) {
			t.Errorf("item body %q does not name %s", it.Body, it.Risk.Harness)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, harnesses) {
		t.Errorf("risk-unaccepted items for %q, want %q", got, harnesses)
	}
}

func TestARefusedUnattendedCrewBoatLeavesOneInboxItemPerHarness(t *testing.T) {
	r := newAcceptRig(t)

	wantAcceptanceRefusal(t, r.launch("first", "copilot"), "copilot")
	r.wantItems(t, "copilot")
	wantAcceptanceRefusal(t, r.launch("second", "copilot"), "copilot")
	r.wantItems(t, "copilot")
	wantAcceptanceRefusal(t, r.launch("third", "codex"), "codex")
	r.wantItems(t, "codex", "copilot")

	if boats := r.boats(t); len(boats) != 0 {
		t.Errorf("refused boats left windows: %+v", boats)
	}
}

func TestWithdrawingAcceptanceRefusesNewCrewBoatsAndLeavesRunningOnes(t *testing.T) {
	r := newAcceptRig(t)
	store := &riskaccept.Store{Home: r.home}
	var ids []string
	for _, risk := range riskaccept.Risks("copilot", "darwin") {
		ids = append(ids, risk.ID)
	}
	if _, err := store.Accept("harbor", "copilot", "darwin", ids, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := r.launch("first", "copilot"); err != nil {
		t.Fatalf("crew launch on an accepted fleet = %v", err)
	}
	r.wantItems(t)

	if err := store.Withdraw("harbor", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}

	wantAcceptanceRefusal(t, r.launch("second", "copilot"), "copilot")
	r.wantItems(t, "copilot")
	boats := r.boats(t)
	if len(boats) != 1 || boats[0].Name != "first" || boats[0].State == sessionhost.CrewAnchored {
		t.Errorf("crew = %+v, want only the boat launched before, still running", boats)
	}
}

func TestARefusedScoutCrewBoatLeavesTheInboxItem(t *testing.T) {
	r := newAcceptRig(t)
	t.Setenv(launcher.ScoutEnv, r.home)

	wantAcceptanceRefusal(t, r.launch("mate", "copilot"), "copilot")

	r.wantItems(t, "copilot")
}
