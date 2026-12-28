package ships

// The sandbox warning on the ship list, and the route that turns Copilot's sandbox off for one ship.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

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

// launchedAgo stamps the ship's launch, as the launcher stamps one.
func (p *answerPane) launchedAgo(age time.Duration) time.Time {
	p.t.Helper()
	at := time.Now().Add(-age).UTC().Truncate(time.Second)
	if err := p.s.setSessionOptions(context.Background(), "alpha", map[string]string{"launched": at.Format(time.RFC3339)}); err != nil {
		p.t.Fatal(err)
	}
	return at
}

const command = "/sandbox disable session\r"

// newCopilotPane draws Copilot's message box, holding what has been read since the last CR, or with a prompt open its
// menu in the box's place. With opens, the menu takes the box's place as soon as something is typed.
func newCopilotPane(t *testing.T, prompt bool, opens ...bool) *answerPane {
	t.Helper()
	const script = `
$| = 1;
open(L, ">", $ARGV[0]);
my ($menu, $opens) = @ARGV[1, 2];
my $rule = "\xe2\x94\x80" x 40;
my $t = $menu ? "/sandbox disable session" : "";
sub draw {
	print "\e[2J\e[H";
	print $menu ? "\xe2\x9d\xaf $t\r\n\xe2\x94\x82 1. Yes \xe2\x94\x82\r\n" : "$rule\r\n\xe2\x9d\xaf $t\r\n$rule\r\n / commands";
}
draw();
while (sysread(STDIN, my $b, 4096)) {
	my $read = $b;
	$b =~ s/\e\[[0-9;?]*[ -\/]*[\@-~]//g;
	for (split /(\r)/, $b) { if ($_ eq "\r") { $t = "" } else { $t .= $_ } }
	$menu ||= $opens;
	draw();
	syswrite(L, $read);
}`
	flag := func(on bool) string {
		if on {
			return "1"
		}
		return "0"
	}
	// The screen is drawn before the keys are logged, so a test that has seen a key sees the screen too.
	return newPaneRunning(t, "copilot", nil, func(stdin string) string {
		file := stdin + ".pl"
		if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		return "stty raw -echo; exec perl " + file + " " + stdin + " " + flag(prompt) + " " + flag(len(opens) > 0 && opens[0])
	})
}

func TestTurningTheSandboxOffTypesTheSessionCommandAndAnswersNoStop(t *testing.T) {
	t.Parallel()
	p := newCopilotPane(t, false)
	var sent string
	launched := p.launchedAgo(time.Minute)
	p.s.SandboxedAt = func(string) time.Time { return launched.Add(time.Second) }
	// A sandbox that blocks the hooks leaves a working ship with no state.
	for _, state := range []struct{ state, reason string }{{"needs_you", "stop"}, {"working", ""}, {"", ""}} {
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

	p.s.CopilotPromptOpen = func(string) bool { return true }
	refused("with a form or another prompt open that only the server or the transcript shows")
	p.s.CopilotPromptOpen = nil

	p.s.Questions = func(string, string) []conversation.Item { return []conversation.Item{{ID: "ev-1"}} }
	refused("with a question pending in the transcript")
	p.s.Questions = nil

	p.launchedAgo(0)
	p.s.SandboxedAt = func(string) time.Time { return time.Time{} }
	if err := p.s.setPaneState(context.Background(), p.hostPane(), "", ""); err != nil {
		t.Fatal(err)
	}
	refused("to a ship just launched that has no state and no sandboxed call")
	launched := p.launchedAgo(time.Minute)
	p.s.SandboxedAt = func(string) time.Time { return launched.Add(-time.Second) }
	refused("to a ship whose only sandboxed call is from before this launch")
	p.holdSent("")
}

func TestTurningTheSandboxOffWithUnreadablePromptsNeedsTheMessageBox(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "copilot", nil)
	p.needsYou("stop")
	p.s.TranscriptPrompts = func(string, string) (conversation.Prompts, bool) { return conversation.Prompts{}, true }
	if code, body := p.sandboxOff(); code != http.StatusConflict {
		t.Errorf("POST sandbox-off = %d %s, want 409", code, body)
	}
	p.holdSent("")
}

func TestTurningTheSandboxOffNeverPressesEnterOnAPromptThatJustOpened(t *testing.T) {
	t.Parallel()
	t.Run("that only the screen shows", func(t *testing.T) {
		t.Parallel()
		p := newCopilotPane(t, true)
		p.needsYou("stop")
		if code, body := p.sandboxOff(); code != http.StatusConflict {
			t.Errorf("POST sandbox-off = %d %s, want 409", code, body)
		}
		p.holdSent("")
	})
	t.Run("that takes the box as the command is typed", func(t *testing.T) {
		t.Parallel()
		p := newCopilotPane(t, false, true)
		p.needsYou("stop")
		p.s.TranscriptPrompts = func(string, string) (conversation.Prompts, bool) { return conversation.Prompts{Known: true}, true }
		if code, body := p.sandboxOff(); code != http.StatusConflict {
			t.Errorf("POST sandbox-off = %d %s, want 409", code, body)
		}
		p.holdSent(strings.TrimSuffix(command, "\r"))
	})
	t.Run("while the command was typed", func(t *testing.T) {
		t.Parallel()
		p := newCopilotPane(t, false)
		p.needsYou("stop")
		checks := 0
		p.s.CopilotPromptOpen = func(string) bool { checks++; return checks == 2 }
		if code, body := p.sandboxOff(); code != http.StatusConflict {
			t.Errorf("POST sandbox-off = %d %s, want 409", code, body)
		}
		p.holdSent(strings.TrimSuffix(command, "\r"))
		// The command is still typed, so a second try only presses Enter.
		if code, body := p.sandboxOff(); code != http.StatusOK {
			t.Errorf("POST sandbox-off again = %d %s, want 200", code, body)
		}
		if got := p.sentWith(command); got != command {
			t.Errorf("the pane read %q, want %q", got, command)
		}
	})
}
