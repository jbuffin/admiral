package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// startRecorder is a session host that keeps the one session it is asked to start.
type startRecorder struct {
	sessionhost.SessionHost
	spec sessionhost.SessionSpec
}

func (*startRecorder) EnsureFleet(context.Context, string) error        { return nil }
func (*startRecorder) HasSession(context.Context, string) (bool, error) { return false, nil }
func (*startRecorder) Sync(context.Context) error                       { return nil }
func (r *startRecorder) StartSession(_ context.Context, spec sessionhost.SessionSpec) (sessionhost.PaneID, error) {
	r.spec = spec
	return "%1", nil
}

func TestTheSetupTerminalTakesItsHomeFromTheChildEnvironment(t *testing.T) {
	// The server's own environment is not what its children start from on Windows.
	t.Setenv("HOME", "/server/home")
	t.Cleanup(childenv.Use(func() []string { return []string{"HOME=/fresh/home", "PATH=/bin"} }))
	host := &startRecorder{}
	mux := http.NewServeMux()
	(&Service{Host: host, Setup: &SetupCommand{Exe: "admiral", Home: "/data"}}).Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/setup", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/setup = %d %s", rec.Code, rec.Body)
	}
	if got := host.spec.Env["HOME"]; got != "/fresh/home" {
		t.Errorf("the setup terminal's HOME = %q, want the child environment's /fresh/home", got)
	}
}
