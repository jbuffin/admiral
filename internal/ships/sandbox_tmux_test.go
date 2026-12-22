package ships

// The sandbox warning on the ship list, and the route that turns Copilot's sandbox off for one ship.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestShipsMessageCarriesTheSandboxWarningAndItChangesLive(t *testing.T) {
	t.Parallel()
	s, _ := tailService(t)
	var warning *Sandbox
	s.Sandbox = func(string) *Sandbox { return warning }
	before := s.signature()

	warning = &Sandbox{Platform: "windows", Cause: "policy"}
	want := map[string]any{"platform": "windows", "cause": "policy"}
	if got := wireShips(t, s)[0]["sandbox"]; !reflect.DeepEqual(got, want) {
		t.Errorf("ships message sandbox = %v, want %v", got, want)
	}
	if s.signature() == before {
		t.Errorf("the signature did not change with the warning, so no ships message would be broadcast")
	}
	warning = nil
	if got, ok := wireShips(t, s)[0]["sandbox"]; ok {
		t.Errorf("ships message sandbox = %v with the sandbox off, want no field", got)
	}
}

func (p *answerPane) sandboxOff() (int, string) {
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ships/alpha/sandbox-off", nil))
	return rec.Code, rec.Body.String()
}

func TestTurningTheSandboxOffTypesTheSessionCommandAndAnswersNoStop(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	const command = "/sandbox disable session\r"
	var sent string
	// A sandbox that blocks the hooks leaves a working ship reading as not started.
	for _, state := range []struct{ state, reason string }{{"needs_you", "stop"}, {"working", ""}, {"needs_you", "not_started"}} {
		if err := p.s.setPaneState(context.Background(), p.hostPane(), state.state, state.reason); err != nil {
			t.Fatal(err)
		}
		if err := p.s.Host.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if code, body := p.sandboxOff(); code != http.StatusOK {
			t.Fatalf("POST sandbox-off with the pane %s %s = %d %s, want 200", state.state, state.reason, code, body)
		}
		want := sent + command
		if sent = p.sentWith(want); sent != want {
			t.Fatalf("the pane read %q, want %q", sent, want)
		}
		if got := p.option(sessionhost.OptStopAnswered); got != "" {
			t.Errorf("@admiral-stop-answered = %q, want none: the engineer has not answered the ship", got)
		}
	}

	// Typing into an open dialog would answer it.
	for _, reason := range []string{"notification:permission_prompt", "question"} {
		p.needsYou(reason)
		if code, body := p.sandboxOff(); code != http.StatusConflict {
			t.Errorf("POST sandbox-off while the pane is on %s = %d %s, want 409", reason, code, body)
		}
	}
	p.holdSent(sent)
}

func TestOnlyACopilotShipIsSentTheSandboxCommand(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", nil)
	p.needsYou("stop")
	if code, body := p.sandboxOff(); code != http.StatusConflict {
		t.Errorf("POST sandbox-off to a Claude ship = %d %s, want 409", code, body)
	}
	p.holdSent("")
}

// Stopped hooks leave the pane's state behind, so an open prompt is also read from the transcript and the ship's server.
func TestTurningTheSandboxOffWaitsForAPromptTheHooksMissedAndForTheShipToStart(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	refused := func(when string) {
		t.Helper()
		if code, body := p.sandboxOff(); code != http.StatusConflict {
			t.Errorf("POST sandbox-off %s = %d %s, want 409", when, code, body)
		}
	}

	// The poll cache has not seen this stop yet.
	p.needsYou("stop")
	if err := p.s.setPaneState(context.Background(), p.hostPane(), "needs_you", "notification:permission_prompt"); err != nil {
		t.Fatal(err)
	}
	refused("with a prompt that opened after the last poll")
	p.needsYou("stop")

	p.s.Approving = func(string, string) bool { return true }
	refused("with a permission prompt open in the transcript")
	p.s.Approving = nil

	p.s.ServerPermissionOpen = func(string, string) bool { return true }
	refused("with a permission prompt open on the ship's server")
	p.s.ServerPermissionOpen = nil

	p.s.Questions = func(string, string) []conversation.Item { return []conversation.Item{{ID: "ev-1"}} }
	refused("with a question pending in the transcript")
	p.s.Questions = nil

	p.s.Sandbox = func(string) *Sandbox { return nil }
	p.needsYou("not_started")
	refused("to a ship that has not started and shows no sandbox warning")
	p.holdSent("")
}
