package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/bridge"
	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAHostThatCannotBeReadiedRefusesEveryUseAtOnceWithTheCause(t *testing.T) {
	h, err := noShipHost(errors.New("no room to copy the program"), version)
	if err != nil {
		t.Fatal(err)
	}
	l := &launcher.Launcher{Home: t.TempDir(), Config: func() *config.Config { return &config.Config{} }}
	h.wire(l)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // a use that waits for the host ends here without the cause

	_, launchErr := l.Launch(launcher.Request{})
	var chatErr *launcher.Error
	errors.As(l.StartChat("work"), &chatErr)
	// Resume, Relaunch and Wake all begin here.
	waitErr := (&ships.Service{Launcher: l, Host: h.sessions}).AwaitHost(ctx)
	mux := http.NewServeMux()
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{t.TempDir()},
		Chat:      config.ChatSettings{Harness: "claude", Model: "opus"},
		Harnesses: []config.Harness{{Name: "claude", Executable: testexe.Program(), Found: true}}}}}
	cfg.ChatProbe = func(string, string, string) (string, string) { return "passed", "" }
	(&chat.Service{Launcher: l, Host: h.sessions, Config: func() *config.Config { return cfg }}).Routes(mux)
	terminal := bridge.New(h.socket, nil)
	h.wireBridge(terminal, t.TempDir())
	terminal.Routes(mux)
	for _, path := range []string{"/api/chat/work/start", "/api/setup"} {
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodPost, path, nil))
		if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "no room to copy the program") {
			t.Errorf("POST %s = %d %s, want a 503 naming the cause", path, res.Code, res.Body)
		}
	}

	for what, got := range map[string]*launcher.Error{"launch": asRefusal(launchErr), "chat": chatErr, "resume": waitErr} {
		if got == nil || got.Status != http.StatusServiceUnavailable || !strings.Contains(got.Msg, "no room to copy the program") {
			t.Errorf("%s = %+v, want a 503 naming the cause", what, got)
		}
	}
}

func asRefusal(err error) *launcher.Error {
	var refused *launcher.Error
	errors.As(err, &refused)
	return refused
}
