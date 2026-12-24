// What a main-screen pane keeps when it grows, against a terminal that repaints only its own screen, as conhost does.
package conptyhost

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// repainting is a talker that, when resized, prints what the test says conhost would.
type repainting struct {
	*talker
	next, due chan []byte
}

func (p *repainting) Read(b []byte) (int, error) {
	if len(p.pending) == 0 {
		// A repaint comes before anything printed after its resize.
		select {
		case p.pending = <-p.due:
		default:
			select {
			case p.pending = <-p.due:
			case chunk, open := <-p.out:
				if !open {
					return 0, io.EOF
				}
				p.pending = chunk
			case <-p.ended:
				return 0, io.EOF
			}
		}
	}
	n := copy(b, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

func (p *repainting) repaints() {}

func (p *repainting) Resize(sessionhost.Size) error {
	select {
	case chunk := <-p.next:
		p.due <- chunk
	default:
	}
	return nil
}

type grown struct {
	*joining
	p *repainting
	v sessionhost.View
}

func growing(t *testing.T) *grown {
	t.Helper()
	p := &repainting{talker: newTalker(), next: make(chan []byte, 1), due: make(chan []byte, 1)}
	h := New("v")
	h.spawn = func(Command) (Process, error) { return p, nil }
	t.Cleanup(h.Close)
	ctx, cancel := context.WithTimeout(t.Context(), joinDeadline)
	t.Cleanup(cancel)
	j := &joining{ctx: ctx, host: h, pane: attach(t, h).start(1, "ship")}
	ship, err := sessionhost.NewPipeHost(j.dial, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	j.ship = ship
	return &grown{joining: j, p: p, v: j.join(t)}
}

func (g *grown) print(t *testing.T, text string) {
	t.Helper()
	g.p.emit(t, []byte(text))
}

// resize resizes the pane, and returns once the repaint, if any, is on the screen.
func (g *grown) resize(t *testing.T, cols, rows int, repaint string) {
	t.Helper()
	const end = "\x1b]0;painted\x07"
	if repaint != "" {
		g.p.next <- []byte(repaint + end)
	}
	if _, err := g.ship.Resize(g.ctx, sessionhost.PaneID(g.pane), cols, rows); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if repaint != "" {
		g.readUntil(t, g.v, end)
	}
}

// painted is conhost's repaint of its screen: the rows from the top, the rest blank, the cursor at row and col.
func painted(rows int, lines []string, row, col int) string {
	all := make([]string, rows)
	copy(all, lines)
	return "\x1b[?25l\x1b[H" + strings.Join(all, "\x1b[K\r\n") + "\x1b[K" + fmt.Sprintf("\x1b[%d;%dH\x1b[?25h", row, col)
}

func numbered(from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("<%03d>", i))
	}
	return out
}

func lines(rows []string) string { return strings.Join(rows, "\r\n") + "\r\n" }

var number = regexp.MustCompile(`<\d{3}>`)

// held is the numbered lines of the pane's scrollback and screen, in the order they are there.
func (g *grown) held(t *testing.T) []string {
	t.Helper()
	s := g.join(t).Snapshot()
	// Rows are run together so that a wrapped line reads whole.
	return number.FindAllString(strings.ReplaceAll(s.Scrollback+"\n"+s.Screen, "\n", ""), -1)
}

// kept checks that lines 1 to last are each held once, in order.
func (g *grown) kept(t *testing.T, last int) {
	t.Helper()
	got, want := g.held(t), numbered(1, last)
	if slices.Equal(got, want) {
		return
	}
	var missing []string
	for _, line := range want {
		if !slices.Contains(got, line) {
			missing = append(missing, line)
		}
	}
	t.Errorf("the pane holds %d of lines 1 to %d; missing %v", len(got), last, missing)
}

// keptBut checks the same, forgiving the loss of lines from to to.
func (g *grown) keptBut(t *testing.T, last, from, to int) {
	t.Helper()
	lost := numbered(from, to)
	others := func(in []string) []string {
		return slices.DeleteFunc(in, func(line string) bool { return slices.Contains(lost, line) })
	}
	if got, want := others(g.held(t)), others(numbered(1, last)); !slices.Equal(got, want) {
		t.Errorf("besides lines %d to %d the pane holds %v, want %v", from, to, got, want)
	}
}

func TestAGrownPaneKeepsItsScrollback(t *testing.T) {
	g := growing(t)
	g.print(t, lines(numbered(1, 200)))
	g.resize(t, 80, 40, painted(40, numbered(178, 200), 24, 1))
	g.kept(t, 200)
}

func TestAPaneKeepsItsScrollbackThroughRepeatedGrowsAndShrinks(t *testing.T) {
	g := growing(t)
	g.print(t, lines(numbered(1, 200)))
	g.resize(t, 80, 40, painted(40, numbered(178, 200), 24, 1))
	g.print(t, lines(numbered(201, 300)))
	g.resize(t, 80, 24, painted(24, numbered(278, 300), 24, 1))
	g.resize(t, 80, 40, painted(40, numbered(278, 300), 24, 1))
	g.kept(t, 300)
}

func TestAPaneGrownInBothDirectionsKeepsItsWrappedLines(t *testing.T) {
	g := growing(t)
	long := numbered(1, 40)
	for i := range long {
		long[i] += strings.Repeat("x", 95)
	}
	g.print(t, lines(append(slices.Clone(long), "<041>")))
	// At 120 columns each long line is one row.
	g.resize(t, 120, 40, painted(40, append(slices.Clone(long[29:]), "<041>"), 13, 1))
	g.kept(t, 41)
}

func TestAPaneWidenedKeepsItsWrappedLines(t *testing.T) {
	g := growing(t)
	long := numbered(1, 40)
	for i := range long {
		long[i] += strings.Repeat("x", 95)
	}
	g.print(t, lines(append(slices.Clone(long), "<041>")))
	g.resize(t, 120, 24, painted(24, append(slices.Clone(long[29:]), "<041>"), 13, 1))
	g.kept(t, 41)
}

// conhost holds only the end of a line that had partly scrolled off, and repaints it over the whole line.
func TestAWidenedPaneLosesAtMostTheLineTheTopOfItsScreenCut(t *testing.T) {
	g := growing(t)
	long := numbered(1, 40)
	for i := range long {
		long[i] += strings.Repeat("x", 95)
	}
	g.print(t, lines(long))
	top := append([]string{long[28][80:]}, long[29:]...)
	g.resize(t, 120, 24, painted(24, top, 13, 1))
	g.keptBut(t, 40, 29, 29)
}

// The emulator's cursor can't be moved on the screen that is not up.
func TestAPaneWidenedUnderTheAlternateScreenLosesNoMoreThanItsScreenHeld(t *testing.T) {
	g := growing(t)
	long := numbered(1, 40)
	for i := range long {
		long[i] += strings.Repeat("x", 95)
	}
	shown := append(slices.Clone(long[29:]), "<041>")
	g.print(t, lines(append(slices.Clone(long), "<041>")))
	g.print(t, "\x1b[?1049h\x1b[H\x1b[2Jfull screen program")
	g.resize(t, 120, 24, painted(24, []string{"full screen program"}, 1, 20))
	g.print(t, "\x1b[?1049l"+painted(24, shown, 13, 1))
	g.keptBut(t, 41, 19, 29)
}

// A one-row pane and the alternate screen may lose the history that the growth pulled down, and no more.
func TestAOneRowPaneThatGrowsLosesNoMoreThanItGrewBy(t *testing.T) {
	g := growing(t)
	g.resize(t, 80, 1, "")
	g.print(t, strings.Join(numbered(1, 20), "\r\n"))
	g.resize(t, 80, 10, painted(10, numbered(20, 20), 1, 6))
	g.keptBut(t, 20, 11, 19)
}

func TestAPaneGrownUnderTheAlternateScreenLosesNoMoreThanItGrewBy(t *testing.T) {
	g := growing(t)
	g.print(t, lines(numbered(1, 200)))
	g.print(t, "\x1b[?1049h\x1b[H\x1b[2Jfull screen program")
	g.resize(t, 80, 40, painted(40, []string{"full screen program"}, 1, 20))
	g.print(t, "\x1b[?1049l"+painted(40, numbered(178, 200), 24, 1))
	g.keptBut(t, 200, 162, 177)
}

func TestAGrownPaneWhoseCursorIsAboveTheLastRowKeepsItsScrollback(t *testing.T) {
	g := growing(t)
	g.print(t, lines(numbered(1, 200))+"\x1b[23;1H")
	g.resize(t, 80, 40, painted(40, numbered(178, 200), 23, 1))
	g.kept(t, 200)
}

func TestAGrowKeepsTheWrapPendingAtTheEndOfTheLastRow(t *testing.T) {
	g := growing(t)
	full := strings.Repeat("y", 80)
	g.print(t, lines(numbered(1, 200))+full)
	g.resize(t, 80, 40, "")
	g.print(t, "z")
	s := g.join(t).Snapshot()
	if !strings.Contains(strings.ReplaceAll(s.Scrollback+"\n"+s.Screen, "\n", ""), full+"z") {
		t.Errorf("the character after a full row did not follow it: screen %q", s.Screen)
	}
}

func TestAPaneGrownWhileItsProgramPrintsKeepsEveryLine(t *testing.T) {
	for _, c := range []struct {
		name string
		// last is the newest line still on its way when the pane grows.
		last int
		// marker is what conhost sends ahead of a repaint while it has output in flight.
		marker string
	}{
		{"fewer lines in flight than rows grown", 276, ""},
		{"behind conhost's size report", 276, "\x1b[8;40;80t"},
		{"more lines in flight than rows grown", 304, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := growing(t)
			g.print(t, lines(numbered(1, 264)))
			inFlight := strings.Join(numbered(265, c.last), "\r\n")
			g.resize(t, 80, 40, inFlight+c.marker+painted(40, numbered(c.last-23, c.last), 24, 6))
			g.kept(t, c.last)
		})
	}
}
