package chat

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// testBuild is the Admiral build the rig's launcher and service both run as.
const testBuild = "1.2.3 abc1234"

func chatRig(t *testing.T) (*launcher.Launcher, string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	root, err := os.MkdirTemp("/tmp", "adm-chat")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"work": map[string]any{
		"name": "Work", "search_roots": []string{root},
		"claude": map[string]any{"executable": exe},
		"chat":   map[string]any{"model": "opus", "effort": "high"}}}})
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(home, "tmux.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(root)
	})
	return &launcher.Launcher{Build: testBuild, Tmux: tmux, Socket: sock, Home: home, Config: func() *config.Config { return cfg }}, home, sock
}

// A server that exits with its last session fails the next call while it shuts down; Admiral's own session prevents that.
func endChat(t *testing.T, l *launcher.Launcher) {
	t.Helper()
	if out, err := exec.Command(l.Tmux, "-S", l.Socket, "set-option", "-s", "exit-empty", "off", ";", "kill-session", "-t", "="+sessionhost.ChatSession("work")+":").CombinedOutput(); err != nil {
		t.Fatalf("kill-session: %v: %s", err, out)
	}
}

func serviceFor(t *testing.T, l *launcher.Launcher, home string) *Service {
	t.Helper()
	m, err := actor.NewMinter(home)
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Launcher: l, Actor: m, Tmux: l.Tmux, Socket: l.Socket, Home: home, Host: runHost(t, l.Tmux, l.Socket)}
}

// runHost is a running host whose tmux calls go through the named binary.
func runHost(t *testing.T, tmux, sock string) sessionhost.SessionHost {
	t.Helper()
	host, _ := sessionhost.StartAt(tmux, sock)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go host.Run(ctx)
	select {
	case <-host.Ready():
	case <-time.After(10 * time.Second): // a failure cap
		t.Fatal("the host never read the sessions")
	}
	return host
}

func TestTheChatsActorTokenSurvivesARestartAndChangesWithANewChatSession(t *testing.T) {
	t.Parallel()
	l, home, _ := chatRig(t)
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	first := serviceFor(t, l, home).ActorToken("work")
	if first == "" {
		t.Fatal("a running chat has no token")
	}
	if again := serviceFor(t, l, home).ActorToken("work"); again != first {
		t.Errorf("after an Admiral restart the token is %q, want the same as before", again)
	}
	if got := serviceFor(t, l, home).ActorToken("other"); got != "" {
		t.Errorf("a fleet with no chat has token %q, want none", got)
	}
	endChat(t, l)
	if gone := serviceFor(t, l, home).ActorToken("work"); gone != "" {
		t.Errorf("an ended chat still has token %q", gone)
	}
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	if next := serviceFor(t, l, home).ActorToken("work"); next == "" || next == first {
		t.Errorf("a new chat session has token %q, want a new one unlike %q", next, first)
	}
}

func TestThePromptKeyMovesWithEachPromptAndStartsOverWithANewSession(t *testing.T) {
	t.Parallel()
	l, home, sock := chatRig(t)
	svc := serviceFor(t, l, home)
	if got := svc.PromptKey("work"); got != "" {
		t.Fatalf("a fleet with no chat has prompt key %q, want none", got)
	}
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	stamp := func(v string) {
		t.Helper()
		out, err := exec.Command(l.Tmux, "-S", sock, "set", "-p", "-t", "="+sessionhost.ChatSession("work")+":", sessionhost.Prefix+sessionhost.ChatPromptOpt, v).CombinedOutput()
		if err != nil {
			t.Fatalf("stamping the prompt: %v: %s", err, out)
		}
	}
	before := svc.PromptKey("work")
	if before == "" {
		t.Fatal("a running chat has no prompt key")
	}
	if again := svc.PromptKey("work"); again != before {
		t.Errorf("with no new prompt the key is %q, want %q", again, before)
	}
	stamp("100")
	first := svc.PromptKey("work")
	stamp("200")
	second := svc.PromptKey("work")
	if first == before || second == first {
		t.Errorf("keys %q, %q, %q: each prompt wants its own", before, first, second)
	}
	endChat(t, l)
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	stamp("200")
	if next := svc.PromptKey("work"); next == second {
		t.Errorf("a new session's key %q repeats the old session's", next)
	}
}
