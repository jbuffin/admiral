package shipconv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopilotDeliveryIsAPromptOfThatTextWrittenSinceItWasAsked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	path := f.copilotPath(sid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	prompt := func(id, text string) string {
		return `{"type":"user.message","id":"` + id + `","timestamp":"2026-01-02T03:04:07.000Z","data":{"content":"` + text + `"}}` + "\n"
	}
	appendTo(t, path, prompt("u1", "carry on"))
	f.copilotShip("pilot", path)

	written := f.svc.CopilotDelivery("pilot", "")

	if written("carry on") {
		t.Error("a prompt from before counts as this delivery")
	}
	appendTo(t, path, prompt("u2", "something else"))
	if written("carry on") {
		t.Error("a prompt of other text counts as this delivery")
	}
	appendTo(t, path, prompt("u3", "carry on"))
	if !written("carry on\n") {
		t.Error("the prompt written since does not count")
	}
}
