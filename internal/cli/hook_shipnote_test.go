// Tests for the ship note a Codex or Copilot ship gets from its SessionStart hook.
package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const wakeContext = "You are Admiral ship Saltpaw.\n- https://github.com/acme/widgets/pull/7 (OPEN, opened by you)"

// harnessNotes are the two events whose hook prints a ship note, each with the reader of its harness's output shape.
var harnessNotes = []struct {
	name, event string
	read        func(t *testing.T, out string) string
}{
	{"copilot", "sessionStart", copilotNote},
	{"codex", "SessionStart", codexNote},
}

// newHookShipRig is a Codex or Copilot ship's environment: a ship's, with no chat.
func newHookShipRig(t *testing.T) *shipNoteRig {
	t.Helper()
	r := newShipNoteRig(t, "saltpaw-ii")
	t.Setenv("ADMIRAL_CHAT_HARNESS", "")
	t.Setenv("ADMIRAL_CHAT_FLEET", "")
	t.Setenv("ADMIRAL_SESSION_HOST", "")
	t.Setenv("COPILOT_CLI_BINARY_VERSION", "")
	return r
}

func runHook(t *testing.T, event string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := Hook([]string{event}, IO{In: strings.NewReader(`{"source":"resume"}`), Out: &out, Err: &errOut}); err != nil {
		t.Fatalf("Hook(%s) = %v, want nil: a hook never fails", event, err)
	}
	return out.String()
}

// copilotNote reads Copilot's shape, which ignores any other key.
func copilotNote(t *testing.T, out string) string {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout = %q, want one JSON object with additionalContext: %v", out, err)
	}
	note, ok := got["additionalContext"].(string)
	if !ok {
		t.Fatalf("stdout = %q, want a top-level additionalContext string", out)
	}
	return note
}

// codexNote reads Codex's shape, which fails the hook on any unknown key.
func codexNote(t *testing.T, out string) string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("stdout = %q, want one JSON object with hookSpecificOutput: %v", out, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Errorf("stdout = %q, want nothing after the JSON object", out)
	}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, []string{"hookSpecificOutput"}) {
		t.Fatalf("top-level keys = %q, want only hookSpecificOutput", keys)
	}
	inner, ok := got["hookSpecificOutput"].(map[string]any)
	if !ok {
		t.Fatalf("hookSpecificOutput in %q is not an object", out)
	}
	if keys := slices.Sorted(maps.Keys(inner)); !slices.Equal(keys, []string{"additionalContext", "hookEventName"}) {
		t.Fatalf("hookSpecificOutput keys = %q, want exactly additionalContext and hookEventName", keys)
	}
	if inner["hookEventName"] != "SessionStart" {
		t.Errorf("hookEventName = %v, want SessionStart", inner["hookEventName"])
	}
	note, ok := inner["additionalContext"].(string)
	if !ok {
		t.Fatalf("additionalContext in %q is not a string", out)
	}
	return note
}

func wantCampaignCommands(t *testing.T, note string) {
	t.Helper()
	for _, want := range []string{"admiral campaigns follow", "admiral campaigns link"} {
		if !strings.Contains(note, want) {
			t.Fatalf("ship note %q does not name %q", note, want)
		}
	}
}

func TestHookGivesACodexOrCopilotShipTheShipNoteWithItsWakeContext(t *testing.T) {
	for _, h := range harnessNotes {
		for _, eventShip := range []string{"", "1"} {
			t.Run(h.name+" event ship "+eventShip, func(t *testing.T) {
				r := newHookShipRig(t)
				t.Setenv("ADMIRAL_EVENT_SHIP", eventShip)
				r.contextFile(t, "saltpaw-ii", wakeContext)
				claude := shipNoteContext(t, r.run(t, sessionStartPayload))
				note := h.read(t, runHook(t, h.event))
				wantCampaignCommands(t, note)
				if !strings.Contains(note, wakeContext) {
					t.Errorf("ship note %q does not hold the context file", note)
				}
				if note != claude {
					t.Errorf("ship note = %q, want the same text admiral ship-note gives, %q", note, claude)
				}
			})
		}
	}
}

func TestHookPrintsTheShipNoteWithNoTmuxPane(t *testing.T) {
	for _, h := range harnessNotes {
		t.Run(h.name, func(t *testing.T) {
			r := newHookShipRig(t)
			r.contextFile(t, "saltpaw-ii", wakeContext)
			for _, name := range []string{"TMUX", "TMUX_PANE", "ADMIRAL_PANE", "ADMIRAL_TMUX_SOCKET"} {
				t.Setenv(name, "")
			}
			note := h.read(t, runHook(t, h.event))
			wantCampaignCommands(t, note)
			if !strings.Contains(note, wakeContext) {
				t.Errorf("ship note %q does not hold the context file", note)
			}
		})
	}
}

func TestHookLeavesTheContextOutWhenItsFileIsALinkTooBigOrNotBesideTheReport(t *testing.T) {
	for _, c := range []struct {
		name  string
		plant func(t *testing.T, r *shipNoteRig)
	}{
		{"a link", func(t *testing.T, r *shipNoteRig) {
			real := filepath.Join(t.TempDir(), "real.md")
			if err := os.WriteFile(real, []byte(wakeContext), 0o600); err != nil {
				t.Fatal(err)
			}
			path := r.contextFile(t, "saltpaw-ii", "x")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"over 16 KiB", func(t *testing.T, r *shipNoteRig) {
			r.contextFile(t, "saltpaw-ii", wakeContext+strings.Repeat("x", 16<<10))
		}},
		{"not beside the report", func(t *testing.T, r *shipNoteRig) {
			r.contextFile(t, "kelpie-iv", wakeContext)
		}},
	} {
		for _, h := range harnessNotes {
			t.Run(h.name+" "+c.name, func(t *testing.T) {
				r := newHookShipRig(t)
				alone := h.read(t, runHook(t, h.event))
				wantCampaignCommands(t, alone)
				c.plant(t, r)
				if got := h.read(t, runHook(t, h.event)); got != alone {
					t.Errorf("ship note = %q, want it as it is with no context file, %q", got, alone)
				}
			})
		}
	}
}

func TestHookPrintsNoShipNoteOutsideACodexOrCopilotShipsSessionStart(t *testing.T) {
	type env = map[string]string
	for _, c := range []struct {
		name  string
		env   env
		event string // "" is the harness's own SessionStart
	}{
		{"a codex chat", env{"ADMIRAL_CHAT_HARNESS": "codex", "ADMIRAL_CHAT_FLEET": "home"}, ""},
		{"a copilot chat", env{"ADMIRAL_CHAT_HARNESS": "copilot", "ADMIRAL_CHAT_FLEET": "home"}, ""},
		{"only the chat harness set", env{"ADMIRAL_CHAT_HARNESS": "codex"}, ""},
		{"only the chat fleet set", env{"ADMIRAL_CHAT_FLEET": "home"}, ""},
		{"a scout", env{"ADMIRAL_SCOUT": "/tmp/checkout"}, ""},
		{"no ship", env{"ADMIRAL_SHIP": ""}, ""},
		{"a codex Stop", nil, "Stop"},
		{"a codex UserPromptSubmit", nil, "UserPromptSubmit"},
		{"a copilot agentStop", nil, "agentStop"},
		{"a claude ship's own session hook", nil, "ShipSessionStart"},
	} {
		for _, h := range harnessNotes {
			t.Run(h.name+" "+c.name, func(t *testing.T) {
				r := newHookShipRig(t)
				r.contextFile(t, "saltpaw-ii", wakeContext)
				// the control: the same ship with nothing changed is told
				wantCampaignCommands(t, h.read(t, runHook(t, h.event)))
				for name, value := range c.env {
					t.Setenv(name, value)
				}
				event := c.event
				if event == "" {
					event = h.event
				}
				if out := runHook(t, event); out != "" {
					t.Errorf("%s printed %q, want nothing", event, out)
				}
			})
		}
	}
}

func TestHookAddsNoShipNoteToAClaudeChatsBrief(t *testing.T) {
	r := newHookShipRig(t)
	r.contextFile(t, "saltpaw-ii", wakeContext)
	t.Setenv("ADMIRAL_HOME", r.home)
	t.Setenv("ADMIRAL_CHAT_HARNESS", "claude")
	t.Setenv("ADMIRAL_CHAT_FLEET", "home")
	writeChatFile(t, r.home, "home", "brief.md", briefText)

	out := runHook(t, "SessionStart")

	event, added := hookContext(t, out)
	if event != "SessionStart" || strings.TrimSpace(added) != strings.TrimSpace(briefText) {
		t.Errorf("stdout = %q, want only the brief", out)
	}
}

func TestHookTellsACodexOrCopilotShipToAskWithItsQuestionFormOrEndOnAPartialReport(t *testing.T) {
	for _, h := range harnessNotes {
		t.Run(h.name, func(t *testing.T) {
			newHookShipRig(t)
			wantAskThroughAChannelAdmiralSees(t, h.name+" ship", h.read(t, runHook(t, h.event)))
		})
	}
}
