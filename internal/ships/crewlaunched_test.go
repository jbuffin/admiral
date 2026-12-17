package ships_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

// The page opens a boat's conversation only once its list says there is one, so a Copilot boat's launch record must say so before its first turn ends.
func TestACopilotBoatHasAConversationFromItsLaunchRecord(t *testing.T) {
	t.Parallel()
	const own, other = "22222222-2222-4333-8444-555555555555", "33333333-2222-4333-8444-555555555555"
	h := fakehost.New()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go h.Run(ctx)
	<-h.Ready()
	dir := t.TempDir()
	if _, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "pilot", Dir: dir, Argv: []string{"copilot"}, Options: [][2]string{{"name", "pilot"}}}); err != nil {
		t.Fatal(err)
	}
	record := "1700000000000000000 launch /x/session-state/" + own + "/events.jsonl"
	boats := []struct {
		name, harness, record, started string
		want                           bool
	}{
		{"bound", "copilot", record, own, true},
		{"strayed", "copilot", record, other, false},
		{"unrecorded", "copilot", "", own, false},
		{"hooked", "copilot", "1700000000000000000 startup /x/session-state/" + own + "/events.jsonl", own, false},
		{"claude", "claude", record, own, false},
	}
	for _, b := range boats {
		spec := sessionhost.PaneSpec{Name: b.name, Harness: b.harness, Dir: dir, Env: map[string]string{"PATH": "/bin"},
			Command: []string{"/bin/" + b.harness, "--session-id", b.started}}
		if b.record != "" {
			spec.PaneOptions = [][2]string{{"transcript", b.record}}
		}
		if _, err := h.StartPane(ctx, "pilot", spec); err != nil {
			t.Fatal(err)
		}
	}

	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	list := (&ships.Service{Host: h, State: st, Launcher: &launcher.Launcher{Home: t.TempDir(), Config: func() *config.Config { return &config.Config{} }}}).List()

	if len(list) != 1 || len(list[0].Crew) != len(boats) {
		t.Fatalf("list = %+v, want the ship with %d boats", list, len(boats))
	}
	got := map[string]bool{}
	for _, b := range list[0].Crew {
		got[b.Name] = b.Conversation
	}
	for _, b := range boats {
		if got[b.name] != b.want {
			t.Errorf("boat %s conversation = %v, want %v", b.name, got[b.name], b.want)
		}
	}
	if wire, _ := json.Marshal(list); strings.Contains(string(wire), "events.jsonl") {
		t.Errorf("wire = %s, want no transcript path", wire)
	}
}
