package keymap_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/keymap"
)

// Screens recorded from Copilot 1.0.109 in tmux; the -rows one is a capture with no wrapped lines joined.
func TestCopilotBoxIsFoundOnlyOnAScreenThatShowsIt(t *testing.T) {
	boxes := map[string]string{
		"box-idle-empty.txt":           "",
		"box-idle-empty-rows.txt":      "",
		"box-idle-short.txt":           "say only the word ok",
		"box-idle-short-80.txt":        "say only the word ok",
		"box-working-empty.txt":        "",
		"box-working-queued-empty.txt": "",
		"box-working-enqueued.txt":     "",
		"box-working-pending.txt":      "",
		"box-paste-three-lines.txt":    "first line of a paste\nsecond line of a paste\nthird line: reply with only the word ok",
		"box-paste-collapsed.txt":      "[Paste #1 - 81 lines]",
		"box-slash-hint.txt":           "/model [plan|fusion|--session|--global|--repo|--local|--plan|<model-id>]",
		"box-slash-list.txt":           "/add-dir",
	}
	for file, want := range boxes {
		got, ok := keymap.CopilotBox(copilotCapture(t, file))
		if !ok || got != want {
			t.Errorf("%s: CopilotBox = %q, %v; want %q, true", file, got, ok, want)
		}
	}
	if got, ok := keymap.CopilotBox(copilotCapture(t, "box-idle-wrapped.txt")); !ok || !strings.HasSuffix(got, "reply with only the word ok please") {
		t.Errorf("box-idle-wrapped.txt: CopilotBox = %q, %v; want both rows", got, ok)
	}
	others, err := filepath.Glob(filepath.Join("testdata", "copilot", "nobox-*.txt"))
	if err != nil || len(others) != 6 {
		t.Fatalf("nobox screens = %v, %v; want 6", others, err)
	}
	for _, file := range append(others, "permission-menu.txt", "question-menu.txt", "question-after-digit.txt") {
		file = filepath.Base(file)
		if got, ok := keymap.CopilotBox(copilotCapture(t, file)); ok {
			t.Errorf("%s: CopilotBox = %q, true; want no message box", file, got)
		}
	}
}
