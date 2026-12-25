// The chat against a session host's pipe.
package chat

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTheFirstChatStartsWithNoHostRunning(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{t.TempDir()},
		Harnesses: []config.Harness{{Name: "claude", Executable: testexe.Program(), Found: true, Env: map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}}},
		Chat:      config.ChatSettings{Harness: "claude", Model: "opus"}}}}
	pipe := hosttest.New(t)
	host := pipe.Server(t)
	minter, err := actor.NewMinter(home)
	if err != nil {
		t.Fatal(err)
	}
	read := func() *config.Config { return cfg }
	s := &Service{Host: host, Hub: server.NewHub(), Home: home, Config: read, Socket: pipeproto.Socket, Actor: minter,
		Launcher: &launcher.Launcher{Build: testBuild, Home: home, Pipe: true, Socket: pipeproto.Socket, Ops: host, Fleets: host, Config: read}}
	mux := http.NewServeMux()
	s.Routes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/chat/work/start", nil))

	if rec.Code != http.StatusOK || pipe.Starts() != 1 {
		t.Fatalf("start = %d %s, %d hosts started", rec.Code, rec.Body, pipe.Starts())
	}
	if s.ActorToken("work") == "" {
		t.Error("the running chat has no token")
	}
	if s.PromptKey("work") == "" {
		t.Error("the running chat has no prompt key")
	}

	pipe.Exit()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/chat/work/start", nil))
	if rec.Code != http.StatusOK || pipe.Starts() != 2 {
		t.Errorf("start after the host exited = %d %s, %d hosts started", rec.Code, rec.Body, pipe.Starts())
	}
}
