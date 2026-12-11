package launcher

// A chat ended a moment ago, which the view still lists, does not stop the next one from starting.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// staleHost is a host whose tmux has no session left while its view lists one, until the view is read again.
type staleHost struct {
	sessionhost.Ops
	rows    []sessionhost.Session
	started []string
}

func (h *staleHost) EnsureFleet(context.Context, string) error { return nil }
func (h *staleHost) AwaitRead(context.Context, string) error   { return nil }

func (h *staleHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return slices.Clone(h.rows), nil
}

func (h *staleHost) SyncSocket(context.Context, string) error {
	h.rows = nil
	return nil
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

func TestStartChatDoesNotTakeAnEndedChatTheViewStillListsForARunningOne(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	exe := filepath.Join(root, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Answers as a server with no session does, to a caller that asks tmux directly.
	tmux := filepath.Join(root, "tmux")
	script := "#!/bin/sh\ncase \" $* \" in *\" has-session \"*) echo \"can't find session\" >&2; exit 1 ;; esac\n"
	if err := os.WriteFile(tmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	dock := config.Harness{Name: "claude", Executable: exe, Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": root}}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{root},
		Chat: config.ChatSettings{Harness: "claude", Model: "opus"}, Harnesses: []config.Harness{dock}}}}
	cfg.ChatProbe = func(fleet, harness, capability string) (string, string) { return "passed", "" }

	// A fleet's socket path under t.TempDir is longer than a unix socket holds.
	home, err := os.MkdirTemp("/tmp", "sv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	session := sessionhost.ChatSession("work")
	sock, err := sessionhost.FleetSocket(home, "work", []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	host := &staleHost{rows: []sessionhost.Session{{Name: session, Socket: sock}}}
	l := &Launcher{Tmux: tmux, Home: home, Fleets: host, Ops: host, Config: func() *config.Config { return cfg }}

	// A refusal is an answer too: only silence with no chat is the failure.
	if err := l.StartChat("work"); err == nil && !slices.Equal(host.started, []string{session}) {
		t.Errorf("StartChat = nil and started %q, want the chat %q started or an error saying why not", host.started, session)
	}
}
