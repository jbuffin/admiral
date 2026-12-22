package ships_test

import (
	"context"
	"encoding/json"
	"github.com/jbuffin/admiral/internal/testexe"
	"path/filepath"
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
	sessions := filepath.ToSlash(testexe.Abs("/srv/x")) + "/session-state/"
	if _, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "pilot", Dir: dir, Argv: []string{"copilot"}, Options: [][2]string{{"name", "pilot"}}}); err != nil {
		t.Fatal(err)
	}
	record := "1700000000000000000 launch " + sessions + own + "/events.jsonl"
	boats := []struct {
		name, harness, record, started string
		hook                           string
		want                           bool
	}{
		{"bound", "copilot", record, own, "", true},
		{"strayed", "copilot", record, other, "", false},
		{"strayed-hooked", "copilot", record, other, sessions + own + "/events.jsonl", false},
		{"unrecorded", "copilot", "", own, "", false},
		{"unrecorded-hooked", "copilot", "", own, sessions + own + "/events.jsonl", true},
		{"startup", "copilot", "1700000000000000000 startup " + sessions + own + "/events.jsonl", own, "", false},
		{"claude", "claude", record, own, "", false},
	}
	for _, b := range boats {
		spec := sessionhost.PaneSpec{Name: b.name, Harness: b.harness, Dir: dir, Env: map[string]string{"PATH": "/bin"},
			Command: []string{"/bin/" + b.harness, "--session-id", b.started}}
		if b.record != "" {
			spec.PaneOptions = [][2]string{{"transcript", b.record}}
		}
		if b.hook != "" {
			spec.PaneOptions = append(spec.PaneOptions, [2]string{"crew-transcript", b.hook})
		}
		if _, err := h.StartPane(ctx, "pilot", spec); err != nil {
			t.Fatal(err)
		}
	}

	// An option set above the boat's pane is not the boat's.
	if _, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "tender", Dir: dir, Argv: []string{"copilot"}, Options: [][2]string{{"name", "tender"}, {"transcript", record}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.StartPane(ctx, "tender", sessionhost.PaneSpec{Name: "bare", Harness: "copilot", Dir: dir, Env: map[string]string{"PATH": "/bin"},
		Command: []string{"/bin/copilot", "--session-id", own}}); err != nil {
		t.Fatal(err)
	}

	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	list := (&ships.Service{Host: h, State: st, Launcher: &launcher.Launcher{Home: t.TempDir(), Config: func() *config.Config { return &config.Config{} }}}).List()

	got, seen := map[string]bool{}, 0
	for _, sh := range list {
		for _, b := range sh.Crew {
			got[b.Name], seen = b.Conversation, seen+1
		}
	}
	if seen != len(boats)+1 {
		t.Fatalf("list = %+v, want %d boats", list, len(boats)+1)
	}
	if got["bare"] {
		t.Error("boat bare took its session's launch option as its own")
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
