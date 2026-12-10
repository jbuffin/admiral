// New chat's reply when the session it is ending turns out to be gone already.
package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewChatStartsAFreshSessionWhenTheOldOneIsAlreadyGone(t *testing.T) {
	r := newTurnRig(t, "claude")
	r.setState("idle", "")
	before, _ := r.fc.session()
	dir := t.TempDir()
	killed := filepath.Join(dir, "killed")
	// The session ends, and tmux then says what it says of one that ended on its own.
	script := "#!/bin/sh\ncase \" $* \" in *\" kill-session \"*|*\" kill-session\"*)\n" +
		"'" + r.svc.Tmux + "' \"$@\" || exit 1\n: > '" + killed + "'\necho \"can't find session: gone\" >&2\nexit 1;; esac\n" +
		"exec '" + r.svc.Tmux + "' \"$@\"\n"
	wrapper := filepath.Join(dir, "tmux")
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	r.svc.Tmux = wrapper
	r.svc.Host = runHost(t, wrapper, r.svc.Socket)
	r.svc.Launcher.Build = "9.9.9 def5678" // a new build makes New chat start a new session

	mux := http.NewServeMux()
	r.svc.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/chat/work/new", nil))

	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"running":true}` {
		t.Errorf(`New chat = %d %s, want 200 {"running":true}`, rec.Code, got)
	}
	if _, err := os.Stat(killed); err != nil {
		t.Fatal("New chat never ran kill-session through the service's tmux, so this proves nothing:", err)
	}
	after, running := r.fc.session()
	if !running || after.PaneID == before.PaneID {
		t.Errorf("session after = %+v running %v, want a new one in place of pane %s", after, running, before.PaneID)
	}
}
