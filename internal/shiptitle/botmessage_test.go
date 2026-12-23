// A ship whose first prompt is AdmiralBot's message is titled from the message, not the words around it.
package shiptitle

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/shipconv"
)

func TestBotMessageAsTheFirstPromptIsTitledWithoutItsMarker(t *testing.T) {
	for _, c := range []struct{ name, typed string }{
		{"a message", "[Message from AdmiralBot, not the engineer] Tidy the setup page\nReply with: admiral message admiralbot \"<your reply>\""},
		{"a nudge", "[Message from AdmiralBot, not the engineer] Tidy the setup page"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(ship("s1", "codex"))
			w.seeds["s1"] = shipconv.Seed{FirstPrompt: c.typed}
			w.judgeErr = errors.New("no judge harness") // so the first line is the title
			w.run(t, w.service())

			want := map[string]string{"title": "Tidy the setup page", "titled": "1"}
			if got := w.written["s1"]; !reflect.DeepEqual(got, want) {
				t.Errorf("written %q, want %q", got, want)
			}
			if len(w.asked) != 1 || !strings.Contains(w.asked[0], "Tidy the setup page") {
				t.Fatalf("titler prompts %q, want one holding the message", w.asked)
			}
			for _, words := range []string{"[Message from AdmiralBot", "Reply with: admiral message"} {
				if strings.Contains(w.asked[0], words) {
					t.Errorf("titler prompt %q holds %q", w.asked[0], words)
				}
			}
		})
	}
}
