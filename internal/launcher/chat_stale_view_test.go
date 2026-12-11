package launcher

// StartChat asks tmux whether the chat runs: the view's rows can be old, or cut.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// staleHost is a host whose view says what the test gives it, whatever its tmux has.
type staleHost struct {
	sessionhost.Ops
	rows    []sessionhost.Session
	unread  []string
	syncErr error
	started []string
}

func (h *staleHost) Unreadable() []string { return slices.Clone(h.unread) }

func (h *staleHost) EnsureFleet(context.Context, string) error { return nil }
func (h *staleHost) AwaitRead(context.Context, string) error   { return nil }

func (h *staleHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return slices.Clone(h.rows), nil
}

func (h *staleHost) SyncSocket(context.Context, string) error {
	if h.syncErr == nil {
		h.rows = nil
	}
	return h.syncErr
}

func (h *staleHost) SyncSession(context.Context, string) error {
	h.rows = nil
	return nil
}

func (h *staleHost) HasSession(context.Context, string) (bool, error) { return false, nil }

func (h *staleHost) ReadSessions(context.Context) ([]sessionhost.Session, error) { return nil, nil }

func (h *staleHost) ReadOption(context.Context, sessionhost.Target, string) (string, error) {
	return "", sessionhost.ErrNoSession
}

func (h *staleHost) StartSession(_ context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	h.started = append(h.started, spec.Name)
	return "%1", nil
}

// What a tmux server with no such session says to has-session.
const noSession = `echo "can't find session" >&2; exit 1`

// chatRig is a launcher for the fleet "work" over a staleHost. hasSession is the shell the fake tmux runs for
// has-session, with $station the station's socket.
func chatRig(t *testing.T, hasSession string) (l *Launcher, host *staleHost, fleetSock string) {
	t.Helper()
	root := t.TempDir()
	exe := filepath.Join(root, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A fleet's socket path under t.TempDir is longer than a unix socket holds.
	home, err := os.MkdirTemp("/tmp", "sv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	station := filepath.Join(home, "tmux.sock")
	tmux := filepath.Join(root, "tmux")
	script := "#!/bin/sh\nstation='" + station + "'\ncase \" $* \" in *\" has-session \"*) " + hasSession + " ;; esac\n"
	if err := os.WriteFile(tmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	dock := config.Harness{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": root}}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{root},
		Chat: config.ChatSettings{Harness: "claude", Model: "opus"}, Harnesses: []config.Harness{dock}}}}
	cfg.ChatProbe = func(fleet, harness, capability string) (string, string) { return "passed", "" }
	fleetSock, err = sessionhost.FleetSocket(home, "work", []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	host = &staleHost{}
	l = &Launcher{Tmux: tmux, Socket: station, Home: home, Fleets: host, Ops: host, Config: func() *config.Config { return cfg }}
	return l, host, fleetSock
}

// Nothing blocks the launch, and no caller retries a refusal.
func wantStarted(t *testing.T, l *Launcher, host *staleHost) {
	t.Helper()
	session := sessionhost.ChatSession("work")
	if err := l.StartChat("work"); err != nil || !slices.Equal(host.started, []string{session}) {
		t.Errorf("StartChat = %v and started %q, want the chat %q started", err, host.started, session)
	}
}

func TestStartChatDoesNotTakeAnEndedChatTheViewStillListsForARunningOne(t *testing.T) {
	t.Parallel()
	l, host, sock := chatRig(t, noSession)
	host.rows = []sessionhost.Session{{Name: sessionhost.ChatSession("work"), Socket: sock}}
	wantStarted(t, l, host)
}

func TestStartChatStartsAChatThatEndedWhenTheViewCannotBeReadAgain(t *testing.T) {
	t.Parallel()
	l, host, sock := chatRig(t, noSession)
	host.rows = []sessionhost.Session{{Name: sessionhost.ChatSession("work"), Socket: sock}}
	host.syncErr = errors.New("the read failed")
	wantStarted(t, l, host)
}

func TestStartChatSaysSoWhenItCannotTellWhetherTheChatRuns(t *testing.T) {
	t.Parallel()
	l, host, sock := chatRig(t, `echo "server exited unexpectedly" >&2; exit 1`)
	host.rows = []sessionhost.Session{{Name: sessionhost.ChatSession("work"), Socket: sock}}
	host.syncErr = errors.New("the read failed")
	var refused *Error
	err := l.StartChat("work")
	if !errors.As(err, &refused) || refused.Status != http.StatusBadGateway || len(host.started) != 0 {
		t.Errorf("StartChat = %v and started %q, want a 502 and nothing started", err, host.started)
	}
}

func TestStartChatDoesNotDoubleAChatWhoseRowCouldNotBeRead(t *testing.T) {
	t.Parallel()
	// Only the station has the chat, and its row is cut.
	l, host, _ := chatRig(t, `case " $* " in *" $station "*) exit 0 ;; esac; `+noSession)
	host.unread = []string{sessionhost.ChatSession("work")}
	if err := l.StartChat("work"); err != nil || len(host.started) != 0 {
		t.Errorf("StartChat = %v and started %q, want the station's chat reused", err, host.started)
	}
}

func TestStartChatRefusesAChatRunningOnTwoServers(t *testing.T) {
	t.Parallel()
	l, host, sock := chatRig(t, "exit 0")
	session := sessionhost.ChatSession("work")
	host.rows = []sessionhost.Session{{Name: session, Socket: sock}, {Name: session, Socket: l.Socket}}
	var refused *Error
	err := l.StartChat("work")
	if !errors.As(err, &refused) || refused.Status != http.StatusConflict || len(host.started) != 0 {
		t.Errorf("StartChat = %v and started %q, want a 409 and nothing started", err, host.started)
	}
}

func TestStartChatReusesARunningChatThoughAnotherServerIsSilent(t *testing.T) {
	t.Parallel()
	l, host, sock := chatRig(t, `case " $* " in *" $station "*) exit 0 ;; esac; echo "server exited unexpectedly" >&2; exit 1`)
	session := sessionhost.ChatSession("work")
	host.rows = []sessionhost.Session{{Name: session, Socket: sock}, {Name: session, Socket: l.Socket}}
	if err := l.StartChat("work"); err != nil || len(host.started) != 0 {
		t.Errorf("StartChat = %v and started %q, want the station's chat reused", err, host.started)
	}
}
