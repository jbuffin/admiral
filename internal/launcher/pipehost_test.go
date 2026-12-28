// Launches against a session host's pipe, with no tmux and no host running until a launch starts one.
package launcher_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/testexe"
)

// recordedOps keeps the specs a launch sends.
type recordedOps struct {
	sessionhost.Ops
	sessions []sessionhost.SessionSpec
	panes    []sessionhost.PaneSpec
}

func (r *recordedOps) StartSession(ctx context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	r.sessions = append(r.sessions, spec)
	return r.Ops.StartSession(ctx, spec)
}

func (r *recordedOps) StartPane(ctx context.Context, session string, spec sessionhost.PaneSpec) (sessionhost.PaneID, error) {
	r.panes = append(r.panes, spec)
	return r.Ops.StartPane(ctx, session, spec)
}

func pipeLauncher(t *testing.T) (*launcher.Launcher, *recordedOps, *hosttest.Host, sessionhost.SessionHost, string) {
	t.Helper()
	pipe := hosttest.New(t)
	host := pipe.Server(t)
	ops := &recordedOps{Ops: host}
	work := t.TempDir()
	exe := testexe.Idle(t)
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Chat:      config.ChatSettings{Harness: "claude", Model: "opus"},
		Harnesses: []config.Harness{{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"DOCK_KEY": "dock-value"}}}}}}
	cfg.ChatProbe = func(string, string, string) (string, string) { return "passed", "" }
	l := &launcher.Launcher{Pipe: true, Socket: pipeproto.Socket, Home: t.TempDir(), Ops: ops, Fleets: host,
		Config: func() *config.Config { return cfg }}
	return l, ops, pipe, host, work
}

func listed(t *testing.T, host sessionhost.SessionHost, name string) sessionhost.Session {
	t.Helper()
	if err := host.Sync(t.Context()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	rows, _ := host.Snapshot()
	i := slices.IndexFunc(rows, func(s sessionhost.Session) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no session %s in %v", name, rows)
	}
	return rows[i]
}

func TestTheFirstLaunchStartsAHostAndListsTheShip(t *testing.T) {
	l, ops, pipe, host, work := pipeLauncher(t)
	got, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if got.Socket != pipeproto.Socket || pipe.Starts() != 1 {
		t.Errorf("socket %q, %d hosts, want the host's and one", got.Socket, pipe.Starts())
	}
	if row := listed(t, host, got.Session); row.Options["fleet"] != "work" {
		t.Errorf("row = %+v", row)
	}
	env := ops.sessions[0].Env
	if env["DOCK_KEY"] != "dock-value" {
		t.Errorf("the dock's env was not sent: %v", env["DOCK_KEY"])
	}
	for _, dir := range filepath.SplitList(env["PATH"]) {
		if dir == "" || dir == "." {
			t.Errorf("PATH holds %q: %s", dir, env["PATH"])
		}
	}
}

// The session host applies Unset over Env, so a name in both reaches nothing.
func TestALaunchSendsTheDocksClaudeFolder(t *testing.T) {
	l, ops, _, _, work := pipeLauncher(t)
	l.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"] = "/dock/claude"
	if _, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}}); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	spec := ops.sessions[0]
	if spec.Env["CLAUDE_CONFIG_DIR"] != "/dock/claude" || slices.Contains(spec.Unset, "CLAUDE_CONFIG_DIR") {
		t.Errorf("Env holds %q, Unset %v; want the dock's folder sent and kept", spec.Env["CLAUDE_CONFIG_DIR"], spec.Unset)
	}
}

func TestACrewBoatClearsTheShipsVariablesInItsSpec(t *testing.T) {
	l, ops, _, host, work := pipeLauncher(t)
	got, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := l.LaunchCrew(launcher.CrewRequest{Session: got.Session, Name: "scribe", Dir: work}); err != nil {
		t.Fatalf("LaunchCrew: %v", err)
	}
	boat := ops.panes[0]
	if boat.Command[0] == "env" || !slices.Contains(boat.Unset, "ADMIRAL_SHIP") {
		t.Errorf("command %v, unset %v", boat.Command, boat.Unset)
	}
	if row := listed(t, host, got.Session); len(row.Crew) != 1 || row.Crew[0].Name != "scribe" {
		t.Errorf("crew = %+v", row.Crew)
	}
}

func TestTheFirstChatStartsAHostAndKeepsAdmiralsVariablesOut(t *testing.T) {
	t.Setenv("ADMIRAL_SHIP", "not-the-chats")
	l, ops, pipe, host, _ := pipeLauncher(t)
	if err := l.StartChat("work"); err != nil {
		t.Fatalf("StartChat: %v", err)
	}
	listed(t, host, sessionhost.ChatSession("work"))
	env := ops.sessions[0].Env
	if pipe.Starts() != 1 || env["ADMIRAL_CHAT_FLEET"] != "work" {
		t.Errorf("%d hosts, env %v", pipe.Starts(), env["ADMIRAL_CHAT_FLEET"])
	}
	for k, v := range env {
		if strings.HasPrefix(k, "ADMIRAL_") && v == "not-the-chats" {
			t.Errorf("the chat was sent %s", k)
		}
	}
}

func TestAValueOverTheSessionHostsLimitIsARefusalThatNamesIt(t *testing.T) {
	l, _, _, _, work := pipeLauncher(t)
	l.Config().Fleets[0].Harnesses[0].Env["HUGE"] = strings.Repeat("x", sessionhost.MaxMessage)
	_, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	var refused *launcher.Error
	if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest || !strings.Contains(refused.Msg, "HUGE is too long to launch") {
		t.Errorf("Launch = %v, want a refusal naming HUGE", err)
	}
}

// askedFleets tells when a launch starts to wait for the old host to be retired.
type askedFleets struct {
	sessionhost.SessionHost
	asked chan struct{}
	once  *sync.Once
}

func (f askedFleets) AwaitRetired(ctx context.Context) error {
	f.once.Do(func() { close(f.asked) })
	return sessionhost.AwaitRetired(ctx, f.SessionHost)
}

func TestALaunchWhileTheOldHostIsRetiredWorksTheFirstTime(t *testing.T) {
	l, _, pipe, _, work := pipeLauncher(t)
	old, err := pipe.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	release := make(chan struct{})
	host := pipe.Server(t, sessionhost.RetiresFirst(func(context.Context) { <-release; pipe.Exit() }))
	asked := askedFleets{host, make(chan struct{}), &sync.Once{}}
	l.Ops, l.Fleets = host, asked
	launched := make(chan error, 1)
	go func() {
		_, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
		launched <- err
	}()
	<-asked.asked
	close(release)
	if err := <-launched; err != nil || pipe.Starts() != 2 {
		t.Errorf("Launch = %v, %d hosts, want a new one", err, pipe.Starts())
	}
}

func TestAnOrderOverWindowsCommandLineIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	l, ops, _, _, work := pipeLauncher(t)
	l.LineLength = func(argv []string) int { return len(strings.Join(argv, " ")) }
	long := strings.Repeat("x", 40000)
	ship := launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}}
	ship.Prompt = long
	_, err := l.Launch(ship)
	var refused *launcher.Error
	if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest || !strings.Contains(refused.Msg, "too long to launch") {
		t.Errorf("Launch = %v, want a 400 for an order too long", err)
	}
	if entries, _ := os.ReadDir(l.Home); len(entries) != 0 || len(ops.sessions) != 0 {
		t.Errorf("wrote %v and started %d sessions, want nothing", entries, len(ops.sessions))
	}

	ship.Prompt = ""
	got, err := l.Launch(ship)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	err = l.LaunchCrew(launcher.CrewRequest{Session: got.Session, Name: "scribe", Dir: work, Prompt: long})
	if err == nil || !strings.Contains(err.Error(), "too long to launch") || len(ops.panes) != 0 {
		t.Errorf("LaunchCrew = %v with %d panes, want a refusal and none", err, len(ops.panes))
	}

	l.LineLength = func([]string) int { return 40000 }
	if err := l.StartChat("work"); !errors.As(err, &refused) || refused.Status != http.StatusBadRequest || len(ops.sessions) != 1 {
		t.Errorf("StartChat = %v, want a 400 and no chat", err)
	}
}

func TestALaunchOnAPipeThatCannotBeDialedIsRefusedWithTheCause(t *testing.T) {
	l, _, pipe, _, work := pipeLauncher(t)
	pipe.FailDials(errors.New("the pipe belongs to another account"))
	_, err := l.Launch(launcher.Request{Fleet: "work", Harness: "claude", Dir: work, Skill: launcher.Skill{Kind: "none"}})
	var refused *launcher.Error
	if !errors.As(err, &refused) || refused.Status != http.StatusServiceUnavailable || !strings.Contains(refused.Msg, "another account") {
		t.Errorf("Launch = %v, want a 503 naming the cause", err)
	}
}
