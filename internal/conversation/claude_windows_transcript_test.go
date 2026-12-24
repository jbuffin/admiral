// A transcript Claude Code writes on Windows reads like any other.
package conversation_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
)

func TestAWindowsClaudeTranscriptReadsUnchanged(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/claude-windows.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	items := read(t, string(data))
	want := []conversation.Kind{conversation.KindUser, conversation.KindToolCall, conversation.KindAssistant}
	if got := kinds(items); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if items[0].Text != `List the files in src\app.` {
		t.Errorf("user text = %q", items[0].Text)
	}
	if tool := items[1].Tool; tool == nil || tool.Name != "Bash" || !tool.Done || !strings.Contains(tool.Output, "markdown.ts") {
		t.Errorf("tool call = %+v", items[1].Tool)
	}
	if items[2].Text != "Two files: main.ts and markdown.ts." {
		t.Errorf("reply = %q", items[2].Text)
	}
}
