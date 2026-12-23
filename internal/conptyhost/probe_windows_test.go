// A temporary measurement of when real conhost says a resize took effect.
package conptyhost_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

var probeMarker = regexp.MustCompile(`\x1b\[8;\d+;\d+t`)

func TestProbeResizeMarker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	h := onConPTY(t, ctx)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type size struct{ cols, rows int }
	cases := []struct {
		name  string
		say   string
		sizes []size
	}{
		{"right after start", "", []size{{80, 40}}},
		{"idle taller", "", []size{{80, 50}}},
		{"idle wider only", "", []size{{100, 50}}},
		{"idle shorter", "", []size{{100, 30}}},
		{"idle narrower", "", []size{{80, 30}}},
		{"idle smaller both", "", []size{{70, 20}}},
		{"same size", "", []size{{70, 20}}},
		{"back to back", "", []size{{80, 40}, {90, 45}}},
		{"back to back and back", "", []size{{80, 30}, {90, 45}}},
		{"short screen taller", "clear", []size{{90, 50}}},
		{"alternate taller", "alt", []size{{90, 55}}},
		{"alternate wider", "", []size{{110, 55}}},
		{"alternate shorter", "", []size{{110, 30}}},
		{"alternate narrower", "", []size{{80, 30}}},
		{"back on main", "main", []size{{80, 40}}},
		{"to one row", "", []size{{80, 1}}},
		{"from one row", "", []size{{80, 10}}},
	}
	for round := range 6 {
		name := fmt.Sprintf("probe%d", round)
		pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Argv: []string{self, "-test.run=^TestProbeEcho$"}, Env: systemEnv(map[string]string{paneRole: "echo"}), Anchor: true})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		v, err := h.Join(ctx, pane)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		stream := []byte(v.Snapshot().Screen)
		said := 0
		say := func(word string) {
			said++
			from, want := len(stream), []byte(fmt.Sprintf("pong%03d.", said))
			if err := h.SendText(ctx, pane, word+"\r"); err != nil {
				t.Fatalf("SendText: %v", err)
			}
			give := time.After(5 * time.Second)
			for !bytes.Contains(stream[from:], want) {
				select {
				case b, open := <-v.Output():
					if !open {
						t.Fatalf("round %d: the output closed before %q", round, want)
					}
					stream = append(stream, b...)
				case <-give:
					t.Logf("MARKER round %d: no answer to %q: %q", round, word, stream[from:])
					return
				case <-ctx.Done():
					t.Fatalf("round %d: timed out before %q", round, want)
				}
			}
		}
		for i, c := range cases {
			if i > 0 {
				word := c.say
				if word == "" {
					word = "ping"
				}
				say(word)
			}
			from := len(stream)
			for _, s := range c.sizes {
				if _, err := h.Resize(ctx, pane, s.cols, s.rows); err != nil {
					t.Fatalf("Resize: %v", err)
				}
			}
			say("ping")
			say("ping")
			after := stream[from:]
			var found []string
			for _, at := range probeMarker.FindAllIndex(after, -1) {
				found = append(found, fmt.Sprintf("%q at %d", after[at[0]:at[1]], at[0]))
			}
			t.Logf("MARKER round %d %s %v: %d markers [%s] in %d bytes: %q", round, c.name, c.sizes, len(found), strings.Join(found, ", "), len(after), after[:min(len(after), 240)])
		}
		v.Leave()
		if err := h.KillSession(ctx, name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
	}
}

// TestProbeEcho is that pane's program; it does nothing in an ordinary run.
func TestProbeEcho(t *testing.T) {
	if os.Getenv(paneRole) != "echo" {
		return
	}
	for i := range 60 {
		fmt.Fprintf(os.Stdout, "filler %d\r\n", i)
	}
	in := bufio.NewScanner(os.Stdin)
	for said := 1; in.Scan(); said++ {
		switch strings.TrimSpace(in.Text()) {
		case "clear":
			fmt.Fprint(os.Stdout, "\x1b[3J\x1b[2J\x1b[H")
		case "alt":
			fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[2J\x1b[H")
		case "main":
			fmt.Fprint(os.Stdout, "\x1b[?1049l")
		}
		fmt.Fprintf(os.Stdout, "pong%03d.\r\n", said)
	}
}
