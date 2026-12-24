package conformance

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// catShip starts a ship whose pane runs cat, so text typed into it is echoed once and printed again when Enter ends the line.
func (r *rig) catShip(name string) ship {
	r.t.Helper()
	argv := []string{"cat"}
	switch {
	// Without a screen or a terminal nothing echoes to read.
	case r.noProgram != "" || r.noTerminal != "":
		argv = []string{r.bot, filepath.Join(r.t.TempDir(), "gate")}
	// Windows has no cat.
	case runtime.GOOS == "windows":
		argv = []string{r.bot, "-cat"}
	}
	pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: name, Dir: r.t.TempDir(), Options: [][2]string{{"name", name}}, Argv: argv})
	if err != nil {
		r.t.Fatalf("StartSession(%q): %v", name, err)
	}
	return ship{name: name, pane: pane}
}

// lines is how many lines of the pane's capture are exactly text.
func (r *rig) lines(pane sessionhost.PaneID, text string) int {
	r.t.Helper()
	out, err := r.h.Capture(r.ctx, pane)
	if err != nil {
		r.t.Fatalf("Capture: %v", err)
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == text {
			n++
		}
	}
	return n
}

func ops(t *testing.T, factory Factory, bot string) {
	sub(t, "Grow only grows the window, and RestoreSize gives back its exact old size", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("grow", false)
		base, memo, err := r.h.Grow(r.ctx, s.pane, 1, 1)
		if err != nil || memo.Grown || memo.Before != base {
			t.Fatalf("Grow(1, 1) = %+v, %+v, %v; want the window's own size and nothing grown", base, memo, err)
		}
		bigger, memo, err := r.h.Grow(r.ctx, s.pane, base.Cols+20, base.Rows+10)
		if want := (sessionhost.Size{Cols: base.Cols + 20, Rows: base.Rows + 10}); err != nil || bigger != want || !memo.Grown || memo.Before != base {
			t.Fatalf("Grow to %+v = %+v, %+v, %v; want that size, grown from %+v", want, bigger, memo, err, base)
		}
		// Wider but shorter than the window is now: it grows in the one direction only.
		mixed, again, err := r.h.Grow(r.ctx, s.pane, base.Cols+40, base.Rows)
		if want := (sessionhost.Size{Cols: base.Cols + 40, Rows: base.Rows + 10}); err != nil || mixed != want || again.Before != bigger {
			t.Errorf("Grow(%d, %d) = %+v, %+v, %v; want %+v from %+v", base.Cols+40, base.Rows, mixed, again, err, want, bigger)
		}
		if got, err := r.h.RestoreSize(r.ctx, s.pane, again); err != nil || got != bigger {
			t.Errorf("RestoreSize to the second memo = %+v, %v; want %+v", got, err, bigger)
		}
		if got, err := r.h.RestoreSize(r.ctx, s.pane, memo); err != nil || got != base {
			t.Errorf("RestoreSize to the first memo = %+v, %v; want %+v", got, err, base)
		}
		sizes := []string{"largest", ""}
		// A host with no window-size setting of its own has none to restore.
		if r.setOwnWindowSize == nil {
			sizes = nil
		}
		for _, own := range sizes {
			r.setOwnWindowSize(r.t, s.pane, own)
			_, memo, err := r.h.Grow(r.ctx, s.pane, base.Cols+20, base.Rows+10)
			if err != nil || !memo.Grown {
				t.Fatalf("own window-size %q: Grow = %+v, %v; want it grown", own, memo, err)
			}
			if _, err := r.h.RestoreSize(r.ctx, s.pane, memo); err != nil {
				t.Fatalf("own window-size %q: RestoreSize: %v", own, err)
			}
			if got := r.ownWindowSize(r.t, s.pane); got != own {
				t.Errorf("window-size after RestoreSize = %q, want %q", got, own)
			}
		}
		if _, _, err := r.h.Grow(r.ctx, r.missing(s.pane), 10, 10); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("Grow of a missing pane = %v, want ErrPaneGone", err)
		}
		if _, _, err := r.h.Grow(r.ctx, "", 10, 10); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("Grow of no pane = %v, want ErrPaneGone", err)
		}
		if _, err := r.h.RestoreSize(r.ctx, "", memo); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("RestoreSize of no pane = %v, want ErrPaneGone", err)
		}
	})

	sub(t, "Paste types the text and presses no Enter, and PasteMessage ends the line", factory, bot, func(t *testing.T, r *rig) {
		s := r.catShip("paste")
		if err := r.h.Paste(r.ctx, r.missing(s.pane), "x", false); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("Paste into a missing pane = %v, want ErrPaneGone", err)
		}
		_, captureErr := r.h.Capture(r.ctx, "")
		for call, err := range map[string]error{
			"Paste": r.h.Paste(r.ctx, "", "x", false), "PasteMessage": r.h.PasteMessage(r.ctx, "", "x"),
			"SendText": r.h.SendText(r.ctx, "", "x"), "SendKey": r.h.SendKey(r.ctx, "", sessionhost.KeyEnter), "Capture": captureErr,
		} {
			if !errors.Is(err, sessionhost.ErrPaneGone) {
				t.Errorf("%s with no pane = %v, want ErrPaneGone", call, err)
			}
		}
		r.needProgram()
		r.needTerminal()
		if err := r.h.Paste(r.ctx, s.pane, "ab", true); err != nil {
			t.Fatalf("Paste: %v", err)
		}
		r.until("the pasted text is on the screen", func() bool { return r.lines(s.pane, "ab") == 1 })
		// The line is still open, so this paste continues it and Enter then ends the one line "abcd".
		if err := r.h.PasteMessage(r.ctx, s.pane, "cd"); err != nil {
			t.Fatalf("PasteMessage: %v", err)
		}
		r.until("cat printed the one line abcd, echoed and printed", func() bool { return r.lines(s.pane, "abcd") == 2 })
		if got := r.lines(s.pane, "ab") + r.lines(s.pane, "cd"); got != 0 {
			t.Errorf("%d lines read ab or cd alone: the first paste pressed Enter", got)
		}
	})

	sub(t, "a pasted message keeps its lines", factory, bot, func(t *testing.T, r *rig) {
		if r.noProgram == "" && r.noTerminal == "" && r.typed == nil {
			t.Skip("a terminal reads this: the terminal tier reads what arrives there")
		}
		record := filepath.Join(t.TempDir(), "typed")
		pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "lines", Dir: t.TempDir(), Argv: []string{r.bot, "-stdin", record}})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		if err := r.h.PasteMessage(r.ctx, pane, "one\ntwo"); err != nil {
			t.Fatalf("PasteMessage: %v", err)
		}
		// The bracketed-paste marks are the backend's own business.
		marks := strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "")
		read := func() string {
			if r.typed != nil {
				return marks.Replace(r.typed(pane))
			}
			body, _ := os.ReadFile(record)
			return marks.Replace(string(body))
		}
		r.until("the message and its Enter", func() bool { return strings.HasSuffix(read(), "\r") })
		if got := read(); got != "one\ntwo\r" {
			t.Errorf("the pane was typed %q, want %q", got, "one\ntwo\r")
		}
	})

	sub(t, "the start command keeps each argument whole", factory, bot, func(t *testing.T, r *rig) {
		const spaced = "two words --session-id x"
		pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "argued", Dir: t.TempDir(),
			Argv: []string{r.bot, "-stdin", filepath.Join(t.TempDir(), "typed"), "--note", spaced}})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		cmd, err := r.h.ReadPaneStartCommand(r.ctx, pane)
		if err != nil {
			t.Fatalf("ReadPaneStartCommand: %v", err)
		}
		if got, _ := transcriptfs.StartFlag(cmd, "--note"); got != spaced {
			t.Errorf("--note in %q = %q, want %q", cmd, got, spaced)
		}
		if got, ok := transcriptfs.StartFlag(cmd, "--session-id"); ok {
			t.Errorf("an argument's text reads as --session-id %q", got)
		}
	})

	sub(t, "ReadSessionEnv reads what a window of the session would start with", factory, bot, func(t *testing.T, r *rig) {
		if _, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "senv", Dir: t.TempDir(),
			Env: map[string]string{"CONF_SET": "a b=c", "PATH": os.Getenv("PATH")}, Unset: []string{"CONF_UNSET"},
			Argv: []string{r.bot, filepath.Join(t.TempDir(), "gate")}}); err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		for name, want := range map[string]string{"CONF_SET": "a b=c", "CONF_UNSET": "", "CONF_ABSENT": ""} {
			if got, err := r.h.ReadSessionEnv(r.ctx, "senv", name); err != nil || got != want {
				t.Errorf("ReadSessionEnv(%q) = %q, %v; want %q", name, got, err, want)
			}
		}
		if _, err := r.h.ReadSessionEnv(r.ctx, "nobody", "CONF_SET"); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("ReadSessionEnv on a missing session = %v, want ErrNoSession", err)
		}
	})

	sub(t, "ReadSessionOption reads the session's own value, not the pane's", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("sopt", false)
		to := sessionhost.SessionTarget(s.name)
		r.set(to, set("title", "session"))
		r.set(sessionhost.PaneTarget(s.pane), set("title", "pane"), set("url", "pane only"))
		for name, want := range map[string]string{"title": "session", "url": "", "link": ""} {
			if got, err := r.h.ReadSessionOption(r.ctx, s.name, name); err != nil || got != want {
				t.Errorf("ReadSessionOption(%q) = %q, %v; want %q", name, got, err, want)
			}
		}
		if got, err := r.h.ReadOption(r.ctx, to, "title"); err != nil || got != "pane" {
			t.Errorf("ReadOption on the session target = %q, %v; want the pane's %q", got, err, "pane")
		}
		if _, err := r.h.ReadSessionOption(r.ctx, "nobody", "title"); !errors.Is(err, sessionhost.ErrNoSession) {
			t.Errorf("ReadSessionOption on a missing session = %v, want ErrNoSession", err)
		}
		if _, err := r.h.ReadSessionOption(r.ctx, s.name, "No Good"); err == nil {
			t.Error("ReadSessionOption of a bad option name succeeded")
		}
	})
}
