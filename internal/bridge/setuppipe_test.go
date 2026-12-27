// The setup terminal on a session host's pipe.
package bridge

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost/hosttest"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

func TestSetupStartsAHostAndRunsAgainOnceItHasFinished(t *testing.T) {
	dir, bot := t.TempDir(), conformance.PaneBot(t)
	// The pane program waits for the file its first argument names, which is "setup" here.
	t.Chdir(dir)
	pipe := hosttest.New(t)
	host := pipe.Server(t)
	mux := http.NewServeMux()
	(&Service{Host: host, Socket: pipeproto.Socket, Setup: &SetupCommand{Exe: bot, Home: dir}}).Routes(mux)
	call := func(method string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/setup", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/setup = %d %s", method, rec.Code, rec.Body)
		}
		return strings.TrimSpace(rec.Body.String())
	}
	const running, stopped = `{"running":true}`, `{"running":false}`
	events, cancel := host.Subscribe()
	defer cancel()

	if got := call("POST"); got != running || pipe.Starts() != 1 {
		t.Fatalf("first start = %s, %d hosts started", got, pipe.Starts())
	}
	if got := call("GET"); got != running {
		t.Fatalf("status while it runs = %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "setup"), []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for call("GET") != stopped {
		<-events
	}
	if err := os.Remove(filepath.Join(dir, "setup")); err != nil {
		t.Fatal(err)
	}
	if got := call("POST"); got != running || pipe.Starts() != 1 {
		t.Errorf("start again = %s, %d hosts started", got, pipe.Starts())
	}
}

func TestSetupOnAnOutdatedHostSaysSo(t *testing.T) {
	pipe := hosttest.New(t)
	pipe.Outdate("0.9.0")
	mux := http.NewServeMux()
	(&Service{Host: pipe.Server(t), Socket: pipeproto.Socket, Setup: &SetupCommand{Exe: "admiral", Home: t.TempDir()}}).Routes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/setup", nil))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"cause":"host_outdated"`) || pipe.Starts() != 0 {
		t.Errorf("POST /api/setup = %d %s, %d hosts started", rec.Code, rec.Body, pipe.Starts())
	}
}
