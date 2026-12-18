//go:build !windows

package sessionhost

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tmux before 3.6 prints most control bytes of a command's output as text, \x1f as \037.
func TestEveryReadSplitsWhatAnOlderTmuxPrints(t *testing.T) {
	t.Parallel()
	tmux, err := filepath.Abs("testdata/oldtmux")
	if err != nil {
		t.Fatal(err)
	}
	srv, ops, ctx := NewServer(tmux, "unused.sock"), OpenAt(tmux, "unused.sock"), context.Background()
	holds := func(what, value, name string) {
		t.Helper()
		if !strings.Contains(value, name) || strings.Contains(value, "}#{") || strings.Contains(value, `\037#`) {
			t.Errorf("%s = %q, want the field of %s alone", what, value, name)
		}
	}

	rows, err := srv.SessionRows()
	if err != nil || len(rows) != 1 {
		t.Errorf("SessionRows = %q, %v; want one row", rows, err)
	} else {
		holds("session", rows[0][0], "session_name")
		holds("name", rows[0][1], Prefix+"name")
	}

	chat, err := srv.ReadChatOptions(ctx, "%1")
	if err != nil {
		t.Error("ReadChatOptions:", err)
	}
	holds("chat model", chat.Model, ChatModelOption)
	holds("chat transcript", chat.Transcript, TranscriptOption)

	transcript, startCmd, rollouts, err := srv.ReadPaneFacts(ctx, "%1")
	if err != nil {
		t.Error("ReadPaneFacts:", err)
	}
	holds("transcript", transcript, TranscriptOption)
	holds("start command", startCmd, "pane_start_command")
	holds("rollouts", rollouts, RolloutsOption)

	live, err := srv.ReadLivePanes(ctx)
	if err != nil || len(live) != 1 {
		t.Errorf("ReadLivePanes = %q, %v; want one pane", live, err)
	} else {
		holds("live status line", live[0].Statusline, StatuslineOption)
	}

	options, err := ops.ReadOptions(ctx, PaneTarget("%1"), []string{"model", "effort"})
	if err != nil {
		t.Error("ReadOptions:", err)
	}
	holds("effort", options["effort"], Prefix+"effort")

	found, err := ops.ReadPaneSession(ctx, "%1")
	if err != nil || len(found.Panes) != 1 {
		t.Errorf("ReadPaneSession = %+v, %v; want one pane", found, err)
	} else {
		holds("session", found.Session, "session_name")
		holds("crew held", found.Panes[0].CrewHeld, CrewHeldOption)
	}

	// The Host reads these rows over control mode, which escapes them the same way.
	out, err := exec.Command(tmux, rowFormat("n0nce")).Output()
	if err != nil {
		t.Fatal(err)
	}
	whole, cut := ownRows(strings.Split(strings.TrimRight(string(out), "\n"), "\n"), "n0nce")
	if len(whole) != 1 || len(cut) != 0 {
		t.Fatalf("ownRows = %d whole, %d cut; want one whole row of %q", len(whole), len(cut), out)
	}
	if got, want := len(strings.Split(whole[0], sep)), len(strings.Split(rawFormat, sep)); got != want {
		t.Errorf("the row splits into %d fields, want %d", got, want)
	}
}
