package conformance

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"tuios.dev/vt"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// termShip is an anchored ship running panebot as a terminal program.
type termShip struct {
	r                *rig
	name             string
	pane             sessionhost.PaneID
	commands, report string
	asked            int
}

func (r *rig) startTerm(name string) *termShip {
	r.t.Helper()
	s := r.newTerm(name)
	pane, err := r.h.StartSession(r.ctx, sessionhost.SessionSpec{Name: name, Dir: r.t.TempDir(),
		Options: [][2]string{{"name", name}}, Argv: s.argv(), Anchor: true})
	if err != nil {
		r.t.Fatalf("StartSession(%q): %v", name, err)
	}
	return s.ready(pane)
}

// startTermBoat is a crew boat of the ship that runs panebot as a terminal program too.
func (r *rig) startTermBoat(of *termShip, name string) *termShip {
	r.t.Helper()
	s := r.newTerm(of.name)
	pane, err := r.h.StartPane(r.ctx, of.name, sessionhost.PaneSpec{Name: name, Harness: "codex", Dir: r.t.TempDir(),
		Env: clientEnv(), Command: s.argv()})
	if err != nil {
		r.t.Fatalf("StartPane(%q): %v", name, err)
	}
	return s.ready(pane)
}

func (r *rig) newTerm(name string) *termShip {
	r.t.Helper()
	dir := r.t.TempDir()
	s := &termShip{r: r, name: name, commands: filepath.Join(dir, "commands"), report: filepath.Join(dir, "report")}
	if err := os.WriteFile(s.commands, nil, 0o600); err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (s *termShip) argv() []string {
	mode := "-tty"
	if s.r.noTerminal != "" {
		mode = "-pipe"
	}
	return []string{s.r.bot, mode, s.commands, s.report}
}

func (s *termShip) ready(pane sessionhost.PaneID) *termShip {
	s.r.t.Helper()
	s.pane = pane
	s.await("the pane program to be ready", func() bool { return len(s.lines("ready")) > 0 })
	return s
}

// await is rig.until with a failure that still names what was missing when the deadline lands inside a Sync.
func (s *termShip) await(what string, cond func() bool) {
	s.r.t.Helper()
	for !cond() {
		if s.r.ctx.Err() != nil {
			report, _ := os.ReadFile(s.report)
			s.r.t.Fatalf("by the deadline: %s; the pane program reported:\n%s", what, report)
		}
		_ = s.r.h.Sync(s.r.ctx)
	}
}

func (s *termShip) do(command string) {
	s.r.t.Helper()
	f, err := os.OpenFile(s.commands, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.r.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(command + "\n"); err != nil {
		s.r.t.Fatal(err)
	}
}

// lines are the whole report lines starting with prefix, the prefix cut off.
func (s *termShip) lines(prefix string) []string {
	body, _ := os.ReadFile(s.report)
	all := strings.Split(string(body), "\n")
	var out []string
	for _, line := range all[:len(all)-1] {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			out = append(out, rest)
		}
	}
	return out
}

// received is every byte that has reached the pane program.
func (s *termShip) received() string {
	var all []byte
	for _, h := range s.lines("in ") {
		b, err := hex.DecodeString(h)
		if err != nil {
			s.r.t.Fatalf("the pane program reported %q: %v", h, err)
		}
		all = append(all, b...)
	}
	return string(all)
}

var focusSequence = regexp.MustCompile("\x1b\\[[IO]")

// focus spells the focus sequences received, in order: "I" for in, "O" for out.
func (s *termShip) focus() string {
	var out strings.Builder
	for _, seq := range focusSequence.FindAllString(s.received(), -1) {
		out.WriteString(seq[2:])
	}
	return out.String()
}

func (s *termShip) awaitFocus(want, what string) {
	s.r.t.Helper()
	s.await(fmt.Sprintf("%s (focus sequences %q)", what, want), func() bool { return len(s.focus()) >= len(want) })
	if got := s.focus(); got != want {
		s.r.t.Fatalf("%s: focus sequences = %q, want %q", what, got, want)
	}
}

// stillFocus sends a marker after the action under test, so anything that action sent has arrived once the marker has.
func (s *termShip) stillFocus(want, after string) {
	s.r.t.Helper()
	s.asked++
	marker := fmt.Sprintf("<mark %d>", s.asked)
	if err := s.r.h.SendText(s.r.ctx, s.pane, marker); err != nil {
		s.r.t.Fatalf("SendText(%q): %v", marker, err)
	}
	s.await("the marker "+marker, func() bool { return strings.Contains(s.received(), marker) })
	if got := s.focus(); got != want {
		s.r.t.Fatalf("after %s: focus sequences = %q, want %q", after, got, want)
	}
}

func (s *termShip) capture() string {
	s.r.t.Helper()
	out, err := s.r.h.Capture(s.r.ctx, s.pane)
	if err != nil && s.r.ctx.Err() == nil {
		s.r.t.Fatalf("Capture: %v", err)
	}
	return out
}

// setMode returns once the host has read the mode the pane program turned on.
func (s *termShip) setMode(mode string) {
	s.r.t.Helper()
	s.do("set " + mode)
	s.await("the pane to show mode "+mode+" set", func() bool { return strings.Contains(s.capture(), "<set "+mode+">") })
}

func (s *termShip) size() string {
	s.r.t.Helper()
	s.asked++
	id := strconv.Itoa(s.asked) + " "
	s.do("size " + id)
	s.await("the pane program to report its size", func() bool { return len(s.lines("size "+id)) > 0 })
	return strings.TrimSpace(s.lines("size " + id)[0])
}

// viewer is an open View and the output read from it so far.
type viewer struct {
	sessionhost.View
	r   *rig
	got strings.Builder
}

func (r *rig) join(pane sessionhost.PaneID, need string) *viewer {
	r.t.Helper()
	v, err := r.h.Join(r.ctx, pane)
	if err != nil {
		r.t.Fatalf("Join, needed for %s: %v", need, err)
	}
	r.t.Cleanup(v.Leave)
	return &viewer{View: v, r: r}
}

func (v *viewer) readUntil(what string, cond func(string) bool) {
	v.r.t.Helper()
	last := time.Now()
	for !cond(v.got.String()) {
		select {
		case b, ok := <-v.Output():
			if !ok {
				v.r.t.Fatalf("Output closed before %s; it gave %s", what, ends(v.got.String()))
			}
			v.got.Write(b)
			last = time.Now()
		case <-v.r.ctx.Done():
			// A short silence is a reader that fell behind, a long one output that stopped coming.
			v.r.t.Fatalf("no output by the deadline: %s; the last came %v ago; Output gave %s", what, time.Since(last), ends(v.got.String()))
		}
	}
}

// ends is both ends of a long output, quoted.
func ends(s string) string {
	if len(s) <= 600 {
		return strconv.Quote(s)
	}
	return fmt.Sprintf("%d bytes, %q ... %q", len(s), s[:200], s[len(s)-400:])
}

var (
	escapes = regexp.MustCompile("\x1b\\[[0-9;:?]*[ -/]*[@-~]|\x1b\\][^\x07]*\x07|\x1b[()].|[\x0e\x0f]")
	counted = regexp.MustCompile(`<(\d+)>`)
)

// unrow drops styling and row breaks, so that wrapped rows and the raw stream read the same.
func unrow(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(escapes.ReplaceAllString(s, ""))
}

func counts(s string) []int {
	var out []int
	for _, m := range counted.FindAllStringSubmatch(unrow(s), -1) {
		n, _ := strconv.Atoi(m[1])
		out = append(out, n)
	}
	return out
}

func highest(s string) int {
	n := 0
	for _, c := range counts(s) {
		n = max(n, c)
	}
	return n
}

// replayed is the text of a terminal that drew the snapshot and then got the output, as a viewer's does.
// ConPTY redraws cells rather than copying bytes, so the bytes alone repeat text.
func replayed(snap sessionhost.PaneSnapshot, output string) string {
	term := drawn(snap)
	_, _ = term.Write([]byte(output))
	var text strings.Builder
	for i := range term.ScrollbackLen() {
		text.WriteString(strings.TrimRight(term.ScrollbackLine(i).String(), " "))
	}
	text.WriteString(shown(term))
	return text.String()
}

// drawn is a terminal that has drawn the snapshot.
func drawn(snap sessionhost.PaneSnapshot) *vt.Emulator {
	term := vt.NewEmulator(snap.Size.Cols, snap.Size.Rows)
	var draw strings.Builder
	draw.WriteString(strings.ReplaceAll(snap.Scrollback, "\n", "\r\n"))
	draw.WriteString(strings.Repeat("\r\n", snap.Size.Rows))
	rows := strings.Split(snap.Screen, "\n")
	for y, row := range rows {
		fmt.Fprintf(&draw, "\x1b[%d;1H%s", y+1, row)
	}
	fmt.Fprintf(&draw, "\x1b[%d;%dH", snap.Cursor.Y+1, snap.Cursor.X+1)
	// A cursor past the last column waits to wrap; printing the last character again leaves it so.
	if snap.Cursor.X == snap.Size.Cols && snap.Cursor.Y < len(rows) {
		if text := []rune(unrow(rows[snap.Cursor.Y])); len(text) > 0 {
			draw.WriteRune(text[len(text)-1])
		}
	}
	_, _ = term.Write([]byte(draw.String()))
	return term
}

// shown is the text on the terminal's screen, its rows run together.
func shown(term *vt.Emulator) string {
	var text strings.Builder
	for _, row := range strings.Split(term.String(), "\n") {
		text.WriteString(strings.TrimRight(row, " "))
	}
	return text.String()
}

// screenShows is a readUntil condition on the screen of a viewer's terminal. It draws only what is new each time:
// redrawing all of it for every chunk is quadratic, and a reader that once fell behind never caught up.
func screenShows(snap sessionhost.PaneSnapshot, cond func(string) bool) func(string) bool {
	term, fed := drawn(snap), 0
	return func(output string) bool {
		_, _ = term.Write([]byte(output[fed:]))
		fed = len(output)
		return cond(shown(term))
	}
}

func terminal(t *testing.T, factory Factory, bot string) {
	sub(t, "the join snapshot ends exactly where the output starts", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("streamed")
		s.do(`print \e[31m<red>\e[0m`)
		s.do("count")
		s.await("the pane to count past a screenful", func() bool { return highest(s.capture()) >= 1000 })
		v := r.join(s.pane, "the snapshot and the stream")
		snap := v.Snapshot()
		at := highest(snap.Screen)
		defer func() {
			if t.Failed() {
				t.Logf("the pane program stopped counting at %q", s.lines("stopped "))
			}
		}()
		v.readUntil("counting that went on after the Join", screenShows(snap, func(screen string) bool { return highest(screen) >= at+100 }))
		s.do("stop")
		v.readUntil("the end of the counting", screenShows(snap, func(screen string) bool { return strings.Contains(screen, "<end>") }))

		if len(counts(snap.Scrollback)) == 0 {
			t.Errorf("the snapshot's scrollback has none of the counting: %q", snap.Scrollback)
		}
		if !regexp.MustCompile("\x1b\\[[0-9;]*31[0-9;]*m<red>").MatchString(snap.Scrollback + snap.Screen) {
			t.Errorf("the snapshot lost the color of <red>: %q", snap.Scrollback+snap.Screen)
		}
		if snap.Cursor.Y < 0 || snap.Cursor.Y >= snap.Size.Rows || snap.Cursor.X < 0 || snap.Cursor.X > snap.Size.Cols || !snap.Cursor.Visible {
			t.Errorf("the snapshot's cursor = %+v in a pane of %+v", snap.Cursor, snap.Size)
		}
		all := counts(replayed(snap, v.got.String()))
		if len(all) == 0 || all[len(all)-1] < at+100 {
			t.Fatalf("snapshot then output does not reach %d: %v", at+100, all)
		}
		for i := 1; i < len(all); i++ {
			if all[i] != all[i-1]+1 {
				t.Fatalf("snapshot then output counts %d after %d, want each number once and in order; cursor %+v, output starts %.60q",
					all[i], all[i-1], snap.Cursor, v.got.String())
			}
		}
	})

	sub(t, "the join snapshot has the size the pane program sees", factory, bot, func(t *testing.T, r *rig) {
		r.needTerminal()
		s := r.startTerm("sized")
		snap := r.join(s.pane, "the snapshot's size").Snapshot()
		if want := s.size(); fmt.Sprintf("%dx%d", snap.Size.Cols, snap.Size.Rows) != want {
			t.Errorf("the snapshot's size = %+v, the pane program sees %s", snap.Size, want)
		}
	})

	sub(t, "the join snapshot says which modes the pane turned on", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		s := r.startTerm("modes")
		before := r.join(s.pane, "the snapshot's modes")
		if got := before.Snapshot().Modes; got.Focus || got.BracketedPaste || got.Alternate {
			t.Errorf("modes of a pane that turned nothing on = %+v", got)
		}
		before.Leave()
		s.setMode("2004")
		s.setMode("1004")
		s.awaitFocus("O", "the host has noticed ?1004") // it may learn a mode later than the screen shows it
		if got := r.join(s.pane, "the snapshot's modes").Snapshot().Modes; !got.Focus || !got.BracketedPaste || got.Alternate {
			t.Errorf("modes after ?1004 and ?2004 = %+v, want Focus and BracketedPaste", got)
		}
	})

	sub(t, "joining does not resize the pane", factory, bot, func(t *testing.T, r *rig) {
		r.needTerminal()
		s := r.startTerm("unmoved")
		// A size no new client has by default, then handed back to automatic sizing so that one could move it.
		if _, err := r.h.Resize(r.ctx, s.pane, 120, 40); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		s.await("the pane program to see 120x40", func() bool { return slices.Contains(s.lines("winch "), "120x40") })
		if _, err := r.h.ResetSize(r.ctx, s.pane); err != nil {
			t.Fatalf("ResetSize: %v", err)
		}
		before := s.size()
		if before == "80x24" {
			t.Fatal("the pane went back to the default size, so a Join that resized it would not show")
		}
		v := r.join(s.pane, "a viewer that leaves the size alone")
		snap := v.Snapshot().Size
		if after := s.size(); after != before || fmt.Sprintf("%dx%d", snap.Cols, snap.Rows) != before {
			t.Errorf("size before Join %s, after %s, snapshot %+v: want one size throughout", before, after, snap)
		}
	})

	sub(t, "a pasted message arrives bracketed and then Enter", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("pasted")
		s.setMode("2004")
		r.join(s.pane, "input to a viewed pane")
		if err := r.h.PasteMessage(r.ctx, s.pane, "hello pane"); err != nil {
			t.Fatalf("PasteMessage: %v", err)
		}
		want := "\x1b[200~hello pane\x1b[201~\r"
		s.await("the message and its Enter", func() bool { return strings.Contains(s.received(), "\r") })
		if got := s.received(); got != want {
			t.Errorf("the pane received %q, want %q", got, want)
		}
		if err := r.h.PasteMessage(r.ctx, s.pane, "one\ntwo"); err != nil {
			t.Fatalf("PasteMessage: %v", err)
		}
		want += "\x1b[200~one\ntwo\x1b[201~\r"
		s.await("the two lines and their Enter", func() bool { return strings.Count(s.received(), "\r") == 2 })
		if got := s.received(); got != want {
			t.Errorf("the pane received %q, want %q", got, want)
		}
	})

	sub(t, "typed text that starts with a dash arrives literally", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("dashed")
		r.join(s.pane, "input to a viewed pane")
		const text = "-t nowhere"
		if err := r.h.SendText(r.ctx, s.pane, text); err != nil {
			t.Fatalf("SendText(%q): %v", text, err)
		}
		s.await("the typed text", func() bool { return len(s.received()) >= len(text) })
		if got := s.received(); got != text {
			t.Errorf("the pane received %q, want %q", got, text)
		}
	})

	sub(t, "raw bytes arrive byte for byte and in order", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("raw")
		r.join(s.pane, "input to a viewed pane")
		// Longer than one tmux command carries.
		want := "\x1b[A\x00\xff;'\"$-é" + strings.Repeat("0123456789", 2000) + "end"
		// A pseudoconsole takes its input as UTF-8, so a byte that is not reaches the program as U+FFFD.
		console := runtime.GOOS == "windows" && r.noTerminal == ""
		if console {
			want = strings.Replace(want, "\xff", "", 1)
		}
		if err := r.h.SendBytes(r.ctx, s.pane, []byte(want)); err != nil {
			t.Fatalf("SendBytes: %v", err)
		}
		s.await("the raw bytes", func() bool { return len(s.received()) >= len(want) })
		if got := s.received(); got != want {
			t.Errorf("the pane received %d bytes starting %.60q, want %d starting %.60q", len(got), got, len(want), want)
		}
		if console {
			if err := r.h.SendBytes(r.ctx, s.pane, []byte("<\xff>")); err != nil {
				t.Fatalf("SendBytes: %v", err)
			}
			s.await("the invalid byte", func() bool { return strings.HasSuffix(s.received(), ">") && len(s.received()) > len(want) })
			if got := s.received()[len(want):]; got != "<\ufffd>" {
				t.Errorf("an invalid byte arrived as %q, want %q", got, "<\ufffd>")
			}
		}
	})

	sub(t, "a ring in a viewed pane is a Bell event and a bell stamp", factory, bot, func(t *testing.T, r *rig) {
		ch := r.subscribe()
		s := r.startTerm("ringer")
		r.join(s.pane, "a bell from a viewed pane")
		s.do("ring")
		r.expect(ch, "Bell from "+s.name, func(e sessionhost.Event) bool { return e.Kind == sessionhost.Bell && e.Session == s.name })
		if r.own(s.pane, "bell") == "" {
			t.Error("the pane has no bell stamp after its Bell event")
		}
	})

	sub(t, "the first View focuses the pane and the last Leave unfocuses it", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		s := r.startTerm("watched")
		s.setMode("1004")
		s.awaitFocus("O", "a pane that turned on ?1004 with no View open is told it is unfocused")
		first := r.join(s.pane, "focus-in on the first View")
		s.awaitFocus("OI", "the first Join focuses the pane")
		second := r.join(s.pane, "a second View")
		s.stillFocus("OI", "a second Join")
		second.Leave()
		second.Leave()
		s.stillFocus("OI", "one of two Views left, twice")
		first.Leave()
		s.awaitFocus("OIO", "the last Leave unfocuses the pane")
		r.join(s.pane, "focus-in on a returning View")
		s.awaitFocus("OIOI", "a Join after the last Leave focuses the pane again")
	})

	sub(t, "focus is told again when the session's current window moves", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		if r.selectWindow == nil {
			t.Skip("this backend has no current window")
		}
		lead := r.startTerm("moved")
		lead.setMode("1004")
		lead.awaitFocus("O", "a lead with no View open is told it is unfocused")
		boat := r.startTermBoat(lead, "scout")
		boat.setMode("1004")
		boat.awaitFocus("O", "a crew boat with no View open is told it is unfocused")
		r.join(lead.pane, "a View on the lead")
		lead.awaitFocus("OI", "the lead's own Join focuses it")
		r.selectWindow(t, boat.pane)
		boat.awaitFocus("OIO", "a boat with no View stays told it is unfocused when its window becomes current")
		lead.awaitFocus("OIOI", "the viewed lead stays told it is focused when its window stops being current")
	})

	sub(t, "a View that ended stops counting without a Leave", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		if r.dropViewers == nil {
			t.Skip("this backend's Views end only with their pane")
		}
		s := r.startTerm("dropped")
		s.setMode("1004")
		s.awaitFocus("O", "a pane with no View open is told it is unfocused")
		ended := r.join(s.pane, "a View that is then cut off")
		s.awaitFocus("OI", "the Join focuses the pane")
		r.dropViewers(t, s.pane)
		select {
		case <-ended.Done():
		case <-r.ctx.Done():
			t.Fatal("Done did not close when the View's connection ended")
		}
		s.awaitFocus("OIO", "a View that ended stops counting")
		r.join(s.pane, "a View after the one that ended")
		s.awaitFocus("OIOI", "the new View focuses the pane")
		ended.Leave()
		s.stillFocus("OIOI", "a Leave of the View that had ended")
	})

	sub(t, "the join snapshot's scrollback is bounded", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("deep")
		s.do("lines 2500")
		s.await("the last row", func() bool { return strings.Contains(s.capture(), "<row 2500>") })
		rows := strings.Split(r.join(s.pane, "a long history").Snapshot().Scrollback, "\n")
		if len(rows) != 2000 {
			t.Errorf("the snapshot's scrollback has %d rows, from %q to %q, want 2000", len(rows), rows[0], rows[len(rows)-1])
		}
	})

	sub(t, "a pane that grows keeps its scrollback", factory, bot, func(t *testing.T, r *rig) {
		r.needTerminal()
		s := r.startTerm("grown")
		s.do("lines 200")
		s.await("the last row", func() bool { return strings.Contains(s.capture(), "<row 200>") })
		if _, err := r.h.Resize(r.ctx, s.pane, 120, 40); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		s.await("the pane program to see 120x40", func() bool { return slices.Contains(s.lines("winch "), "120x40") })
		s.do("print <grown>")
		s.await("output after the grow", func() bool { return strings.Contains(s.capture(), "<grown>") })
		now := r.join(s.pane, "a grown pane's history").Snapshot()
		var want []string
		for i := 1; i <= 200; i++ {
			want = append(want, fmt.Sprintf("<row %d>", i))
		}
		if got := regexp.MustCompile(`<row \d+>`).FindAllString(now.Scrollback+"\n"+now.Screen, -1); !slices.Equal(got, want) {
			t.Errorf("the grown pane holds %d rows, %q, want rows 1 to 200 once each in order", len(got), got)
		}
	})

	sub(t, "the join snapshot has no scrollback in the alternate screen", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("fullscreen")
		s.do("lines 200")
		s.await("the last row", func() bool { return strings.Contains(s.capture(), "<row 200>") })
		s.setMode("1049")
		snap := r.join(s.pane, "an alternate screen over a history").Snapshot()
		if !snap.Modes.Alternate || snap.Scrollback != "" {
			t.Errorf("modes = %+v, scrollback %.80q, want the alternate screen and no scrollback", snap.Modes, snap.Scrollback)
		}
	})

	sub(t, "a pane that did not turn on focus reporting is sent nothing", factory, bot, func(t *testing.T, r *rig) {
		s := r.startTerm("quiet")
		v := r.join(s.pane, "no focus sequences without ?1004")
		s.stillFocus("", "a Join")
		v.Leave()
		s.stillFocus("", "the last Leave")
	})

	sub(t, "only a pane's own Views focus it, not a View on another pane of its session", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		s := r.startTerm("lead")
		s.setMode("1004")
		s.awaitFocus("O", "a pane that turned on ?1004 with no View open is told it is unfocused")
		boat := r.crewBoat(ship{name: s.name, pane: s.pane}, "scout", "codex")
		r.join(boat.pane, "a View on the crew boat alone")
		s.stillFocus("O", "a Join on the crew boat")
		own := r.join(s.pane, "a View on the lead")
		s.awaitFocus("OI", "the lead's own Join focuses it")
		r.crewBoat(ship{name: s.name, pane: s.pane}, "late", "codex")
		s.stillFocus("OI", "a crew boat started while the lead is viewed")
		own.Leave()
		s.awaitFocus("OIO", "the lead's last Leave unfocuses it while the boat is still viewed")
	})

	sub(t, "an unattended pane that asked for focus reporting rings", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		ch := r.subscribe()
		s := r.startTerm("unattended")
		s.setMode("1004")
		s.do("notify")
		r.expect(ch, "Bell from "+s.name+", which rings once it is told it is unfocused: no focus-out for a pane no View was ever on",
			func(e sessionhost.Event) bool { return e.Kind == sessionhost.Bell && e.Session == s.name })
		if r.own(s.pane, "bell") == "" {
			t.Error("the pane has no bell stamp after its Bell event")
		}
	})

	sub(t, "a pane rings once its last viewer leaves", factory, bot, func(t *testing.T, r *rig) {
		r.needFocus()
		ch := r.subscribe()
		s := r.startTerm("left")
		v := r.join(s.pane, "a ring held while the pane is viewed")
		s.setMode("1004") // asked for while viewed, as a harness starting in an open terminal does
		s.do("notify")
		s.await("the pane program to hold its ring while focused", func() bool { return len(s.lines("held")) > 0 })
		v.Leave()
		r.expect(ch, "Bell from "+s.name+", which rings on the focus-out of the last Leave",
			func(e sessionhost.Event) bool { return e.Kind == sessionhost.Bell && e.Session == s.name })
		if r.own(s.pane, "bell") == "" {
			t.Error("the pane has no bell stamp after its Bell event")
		}
	})

	sub(t, "a resize reaches the View and the pane", factory, bot, func(t *testing.T, r *rig) {
		r.needTerminal()
		s := r.startTerm("resized")
		v := r.join(s.pane, "the View's Sized")
		want := sessionhost.Size{Cols: 101, Rows: 31}
		got, err := r.h.Resize(r.ctx, s.pane, want.Cols, want.Rows)
		if err != nil || got != want {
			t.Fatalf("Resize = %+v, %v, want %+v", got, err, want)
		}
		for sized := (sessionhost.Size{}); sized != want; {
			select {
			case sized = <-v.Sized():
			case <-r.ctx.Done():
				t.Fatalf("no Sized %+v by the deadline, the last was %+v", want, sized)
			}
		}
		s.await("the pane program to see 101x31", func() bool {
			seen := s.lines("winch ")
			return len(seen) > 0 && seen[len(seen)-1] == "101x31"
		})
	})

	sub(t, "a pane that exits stays on screen with its status until it is killed", factory, bot, func(t *testing.T, r *rig) {
		ch := r.subscribe()
		s := r.startTerm("spent")
		v := r.join(s.pane, "a View across the pane's exit")
		s.do("print <last words>")
		v.readUntil("the last words", func(out string) bool { return strings.Contains(out, "<last words>") })
		s.do("exit 3")
		r.expect(ch, "PaneDied with status 3", func(e sessionhost.Event) bool {
			return e.Kind == sessionhost.PaneDied && e.Session == s.name && e.Status == 3 && e.Signal == ""
		})
		if got := r.mustSession(s.name); !got.PaneDead || got.ExitStatus != 3 {
			t.Errorf("session after exit = dead %v status %d, want dead with 3", got.PaneDead, got.ExitStatus)
		}
		after := r.join(s.pane, "the last screen of a dead pane")
		// tmux's exit banner scrolls the top row into the scrollback.
		if got := after.Snapshot().Scrollback + after.Snapshot().Screen; !strings.Contains(unrow(got), "<last words>") {
			t.Errorf("a dead pane's snapshot = %q, want its last words", got)
		}
		select {
		case <-v.Done():
			t.Error("Done closed on a dead pane that is still on screen")
		default:
		}
		if err := r.h.KillSession(r.ctx, s.name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
		for name, view := range map[string]*viewer{"opened before the exit": v, "opened after it": after} {
			select {
			case <-view.Done():
			case <-r.ctx.Done():
				t.Fatalf("Done of the View %s did not close when its session was killed", name)
			}
			for open := true; open; {
				select {
				case _, open = <-view.Output():
				case <-r.ctx.Done():
					t.Fatalf("Output of the View %s did not close after Done", name)
				}
			}
		}
		if _, err := r.h.Join(r.ctx, s.pane); !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("Join of a killed pane = %v, want ErrPaneGone", err)
		}
	})
}
