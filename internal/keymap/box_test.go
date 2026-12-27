package keymap_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/keymap"
)

// Screens recorded from Copilot 1.0.129 in tmux; the -rows one is a capture with no wrapped lines joined.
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

const (
	namedFooter   = " Interactive · Manual Approval · @ files/sessions · # issues      model-name"
	shellFooter   = " ← open sidebar · Shell · Manual Approval  · esc exit shell m model-name"
	narrowShell   = " Shell      model-name"
	sidebarFooter = " ← use sidebar · → close sidebar model-name"
)

type drawn struct {
	block          bool // ╻▄┃╹▀, as on Windows; otherwise ─ rules and ❯
	height, width  int
	sidebar        int // columns left of its │, or none
	above, content []string
	footer         []string
}

// screen draws a pane: the transcript with its scroll bar at the right edge, the box, then the footer on the last row.
func (d drawn) screen() string {
	wide := d.width - d.sidebar
	if d.sidebar > 0 {
		wide--
	}
	var lines []string
	if d.block {
		lines = append(lines, "╻"+strings.Repeat("▄", wide-1))
		for _, row := range d.content {
			lines = append(lines, "┃ "+row)
		}
		lines = append(lines, "╹"+strings.Repeat("▀", wide-1))
	} else {
		lines = append(lines, strings.Repeat("─", wide))
		for i, row := range d.content {
			lines = append(lines, []string{"❯ ", "  "}[min(i, 1)]+row)
		}
		lines = append(lines, strings.Repeat("─", wide))
	}
	lines = append(lines, d.footer...)
	above := d.above
	for len(above)+len(lines) < d.height {
		above = append([]string{strings.Repeat(" ", wide-1) + "┃"}, above...)
	}
	lines = append(above, lines...)
	if d.sidebar > 0 {
		for i := range lines {
			lines[i] = strings.Repeat(" ", d.sidebar) + "│" + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func TestCopilotBoxIsReadInBothDrawings(t *testing.T) {
	for _, block := range []bool{false, true} {
		base := drawn{block: block, height: 40, width: 80, footer: []string{namedFooter}, content: []string{""}}
		for name, c := range map[string]struct {
			change  func(*drawn)
			want    string
			full    bool
			sidebar bool
		}{
			"empty":           {change: func(*drawn) {}},
			"short":           {change: func(d *drawn) { d.content = []string{"say only the word ok"} }, want: "say only the word ok"},
			"wrapped":         {change: func(d *drawn) { d.content = []string{"w0001 w0002", "w0003"} }, want: "w0001 w0002\nw0003"},
			"three lines":     {change: func(d *drawn) { d.content = []string{"one", "two", "three"} }, want: "one\ntwo\nthree"},
			"collapsed paste": {change: func(d *drawn) { d.content = []string{"[Paste #1 - 30 lines]"} }, want: "[Paste #1 - 30 lines]"},
			"slash hint":      {change: func(d *drawn) { d.content = []string{"/model [plan|<model-id>]"} }, want: "/model [plan|<model-id>]"},
			"slash list": {change: func(d *drawn) {
				d.above = []string{"┃ ❯ /add-dir   Allow file access", "┃   /after     Schedule a prompt"}
				d.content = []string{"/add-dir"}
			}, want: "/add-dir"},
			"two footer rows":   {change: func(d *drawn) { d.footer = []string{namedFooter, " ? help"} }},
			"sidebar at 80":     {change: func(d *drawn) { d.sidebar, d.footer = 28, []string{sidebarFooter} }, sidebar: true},
			"sidebar at 120":    {change: func(d *drawn) { d.sidebar, d.width, d.footer = 28, 120, []string{sidebarFooter} }, sidebar: true},
			"text by a sidebar": {change: func(d *drawn) { d.sidebar, d.content, d.footer = 28, []string{"one", "two"}, []string{namedFooter} }, want: "one\ntwo"},
			"scrolled at 24":    {change: scrolled(24, 10), want: strings.Repeat("w\n", 9) + "w", full: true},
			"scrolled at 30":    {change: scrolled(30, 13), want: strings.Repeat("w\n", 12) + "w", full: true},
			"scrolled at 40":    {change: scrolled(40, 18), want: strings.Repeat("w\n", 17) + "w", full: true},
			"a row short at 24": {change: scrolled(24, 9), want: strings.Repeat("w\n", 8) + "w"},
			"one row at 7":      {change: scrolled(7, 1), want: "w"},
		} {
			d := base
			c.change(&d)
			screen := d.screen()
			got, ok := keymap.CopilotBox(screen)
			if !ok || got != c.want || keymap.CopilotBoxFull(screen) != c.full || keymap.CopilotModeHidden(screen) != c.sidebar {
				t.Errorf("block %v, %s: box %q, %v, full %v, sidebar %v; want %q, full %v, sidebar %v", block, name,
					got, ok, keymap.CopilotBoxFull(screen), keymap.CopilotModeHidden(screen), c.want, c.full, c.sidebar)
			}
		}
		for name, change := range map[string]func(*drawn){
			"empty shell box":  func(d *drawn) { d.content, d.footer = []string{"Execute shell command"}, []string{shellFooter} },
			"typed shell box":  func(d *drawn) { d.content, d.footer = []string{"dir"}, []string{shellFooter} },
			"narrow shell box": func(d *drawn) { d.content, d.footer = []string{"dir"}, []string{narrowShell} },
			"shell by a sidebar": func(d *drawn) {
				d.sidebar, d.content, d.footer = 28, []string{"Execute shell command"}, []string{sidebarFooter}
			},
			"another sidebar": func(d *drawn) { d.sidebar, d.footer = 28, []string{" ↑/↓ choose a session"} },
			"model picker": func(d *drawn) {
				d.content = []string{"Search models…"}
				d.footer = []string{" ↑/↓ to navigate · enter to select", " ctrl+x → m manage", " esc to cancel"}
			},
			"text under a sidebar's words": func(d *drawn) {
				d.sidebar, d.content, d.footer = 28, []string{"one"}, []string{sidebarFooter}
			},
			"focused sidebar": func(d *drawn) { d.sidebar, d.footer = 28, []string{" → focus timeline"} },
			"work by a sidebar": func(d *drawn) {
				d.sidebar, d.footer = 28, []string{sidebarFooter, " ◎ Working ctrl+c interrupt"}
			},
			"no footer": func(d *drawn) { d.footer = nil },
		} {
			d := base
			change(&d)
			if got, ok := keymap.CopilotBox(d.screen()); ok {
				t.Errorf("block %v, %s: CopilotBox = %q, true; want no message box", block, name, got)
			}
		}
	}
	// A box is its whole shape: corners in one column and the side in that column on every row between.
	whole := drawn{block: true, height: 10, width: 40, footer: []string{namedFooter}, content: []string{"one", "two"}}.screen()
	for name, screen := range map[string]string{
		"a row without its side": strings.Replace(whole, "┃ two", "  two", 1),
		"no top":                 strings.Replace(whole, "╻", " ", 1),
		"a top one column over":  strings.Replace(whole, "╻", " ╻", 1),
		"a side one column over": strings.Replace(whole, "┃ one", " ┃ one", 1),
		"indented altogether":    strings.NewReplacer("╻", " ╻", "┃ one", " ┃ one", "┃ two", " ┃ two", "╹", " ╹").Replace(whole),
	} {
		if got, ok := keymap.CopilotBox(screen); ok {
			t.Errorf("%s: CopilotBox = %q, true; want no message box", name, got)
		}
	}
}

func scrolled(height, rows int) func(*drawn) {
	return func(d *drawn) {
		d.height = height
		d.content = strings.Split(strings.Repeat("w\n", rows-1)+"w", "\n")
	}
}

func TestCopilotModeIsHiddenOnlyWhereNothingSaysIt(t *testing.T) {
	working := []string{" ◎ Working · 109 B ctrl+c interrupt"}
	for name, c := range map[string]struct {
		box    drawn
		hidden bool
	}{
		"a block box while Copilot works": {drawn{block: true, width: 80, height: 24, content: []string{"dir"}, footer: working}, true},
		"a ruled box while Copilot works": {drawn{width: 80, height: 24, content: []string{"dir"}, footer: working}, false},
		"a block box that says its mode":  {drawn{block: true, width: 80, height: 24, content: []string{"dir"}, footer: []string{namedFooter}}, false},
		"a block box in Plan mode":        {drawn{block: true, width: 80, height: 24, content: []string{"dir"}, footer: []string{" Plan · Manual Approval"}}, false},
		"a block box in Autopilot mode":   {drawn{block: true, width: 80, height: 24, content: []string{"dir"}, footer: []string{" Autopilot · Manual Approval"}}, false},
		"a sidebar over an empty box":     {drawn{width: 80, height: 24, sidebar: 28, content: []string{""}, footer: []string{sidebarFooter}}, true},
		"a sidebar over a named mode":     {drawn{width: 80, height: 24, sidebar: 28, content: []string{"dir"}, footer: []string{namedFooter}}, false},
	} {
		if got := keymap.CopilotModeHidden(c.box.screen()); got != c.hidden {
			t.Errorf("%s: hidden %v, want %v", name, got, c.hidden)
		}
	}
}
