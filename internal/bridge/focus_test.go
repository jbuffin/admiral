// What a pane is told about focus as browsers come and go, and what each browser's own join holds.
package bridge

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

var botDir string

func TestMain(m *testing.M) {
	code := m.Run()
	if botDir != "" {
		_ = os.RemoveAll(botDir)
	}
	os.Exit(code)
}

// buildBot builds the conformance suite's pane program once for the package run.
var buildBot = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "bridgebot")
	if err != nil {
		return "", err
	}
	botDir = dir
	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	out := filepath.Join(dir, "panebot")
	cmd := exec.Command(goBin, "build", "-o", out, "github.com/jbuffin/admiral/internal/sessionhost/conformance/internal/panebot")
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building panebot: %v: %s", err, b)
	}
	return out, nil
})

// paneRig is a running SessionHost with one ship whose pane runs panebot, behind a bridge.
type paneRig struct {
	*rig
	h                sessionhost.SessionHost
	pane             sessionhost.PaneID
	commands, report string
	url              string
	s                *Service
	asked            int
	noFocus          bool // tmux cannot name the panes that want focus reports, so the bridge sends none
}

func newPaneRig(t *testing.T) *paneRig {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux")
	}
	bot, err := buildBot()
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	r.sock = filepath.Join(r.dir, "tmux.sock") // where a host over r.dir keeps its station
	h := sessionhost.Start(r.dir, func() []string { return nil })
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = exec.Command(r.tmux, "-S", r.sock, "kill-server").Run()
	})
	select {
	case <-h.Ready():
	case <-r.ctx.Done():
		t.Fatal("the host was not ready by the deadline")
	}

	p := &paneRig{rig: r, noFocus: !sessionhost.FocusFormats(r.version), h: h, commands: filepath.Join(r.dir, "commands"), report: filepath.Join(r.dir, "report")}
	if err := os.WriteFile(p.commands, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p.pane, err = h.StartSession(r.ctx, sessionhost.SessionSpec{Name: "ship", Dir: t.TempDir(),
		Options: [][2]string{{"name", "ship"}}, Argv: []string{bot, "-tty", p.commands, p.report}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	p.await("the pane program to be ready", func() bool { return len(p.lines("ready")) > 0 })

	// The one place these tests build the bridge.
	p.s = New(r.sock, oneShip{})
	p.s.Host = h
	p.url = r.serve(p.s)
	return p
}

// await rereads the host between looks, which is a round trip to tmux and not a wait on the clock.
func (p *paneRig) await(what string, cond func() bool) {
	p.t.Helper()
	for !cond() {
		if p.ctx.Err() != nil {
			report, _ := os.ReadFile(p.report)
			p.t.Fatalf("by the deadline: %s; the pane program reported:\n%s", what, report)
		}
		_ = p.h.Sync(p.ctx)
	}
}

// watching counts the browsers on the bridge, one that left being counted until its View is gone.
func (p *paneRig) watching() (n int) {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	for _, w := range p.s.watches {
		w.mu.Lock()
		n += len(w.browsers)
		w.mu.Unlock()
	}
	return n
}

func (p *paneRig) do(command string) {
	p.t.Helper()
	f, err := os.OpenFile(p.commands, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		p.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(command + "\n"); err != nil {
		p.t.Fatal(err)
	}
}

// lines are the whole report lines starting with prefix, the prefix cut off.
func (p *paneRig) lines(prefix string) []string {
	body, _ := os.ReadFile(p.report)
	all := strings.Split(string(body), "\n")
	var out []string
	for _, line := range all[:len(all)-1] {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			out = append(out, rest)
		}
	}
	return out
}

func (p *paneRig) received() string {
	var all []byte
	for _, h := range p.lines("in ") {
		b, err := hex.DecodeString(h)
		if err != nil {
			p.t.Fatalf("the pane program reported %q: %v", h, err)
		}
		all = append(all, b...)
	}
	return string(all)
}

var focusSequence = regexp.MustCompile("\x1b\\[[IO]")

// focus spells the focus sequences the pane received, in order: "I" for in, "O" for out.
func (p *paneRig) focus() string {
	var out strings.Builder
	for _, seq := range focusSequence.FindAllString(p.received(), -1) {
		out.WriteString(seq[2:])
	}
	return out.String()
}

// awaitFocus waits for the focus sequences want. Where tmux cannot say which panes want focus reports, the pane is
// never sent any, and the test checks that instead.
func (p *paneRig) awaitFocus(want, what string) {
	p.t.Helper()
	if p.noFocus {
		p.stillFocus("", what)
		return
	}
	p.await(fmt.Sprintf("%s: want focus sequences %q, got %q", what, want, p.focus()),
		func() bool { return len(p.focus()) >= len(want) })
	if got := p.focus(); got != want {
		p.t.Fatalf("%s: focus sequences = %q, want %q", what, got, want)
	}
}

// stillFocus sends a marker after the action under test, so anything that action sent has arrived once the marker has.
func (p *paneRig) stillFocus(want, after string) {
	p.t.Helper()
	if p.noFocus {
		want = ""
	}
	p.asked++
	marker := fmt.Sprintf("<mark %d>", p.asked)
	if err := p.h.SendText(p.ctx, p.pane, marker); err != nil {
		p.t.Fatalf("SendText(%q): %v", marker, err)
	}
	p.await("the marker "+marker, func() bool { return strings.Contains(p.received(), marker) })
	if got := p.focus(); got != want {
		p.t.Fatalf("after %s: focus sequences = %q, want %q", after, got, want)
	}
}

// askFocus turns on ?1004 and returns once the host has told the unwatched pane it is unfocused.
func (p *paneRig) askFocus() {
	p.t.Helper()
	p.do("set 1004")
	p.awaitFocus("O", "a pane that turned on ?1004 with no browser on it")
}

type wsFrame struct {
	typ  websocket.MessageType
	data []byte
}

// client is a browser that is always reading, so a ping is answered while the test looks elsewhere.
type client struct {
	p      *paneRig
	c      *websocket.Conn
	frames chan wsFrame
	got    strings.Builder // output frames since the last join
}

func (p *paneRig) browser() *client {
	p.t.Helper()
	c := &client{p: p, c: p.dial(p.url).c, frames: make(chan wsFrame, 1<<14)}
	go func() {
		defer close(c.frames)
		for {
			typ, data, err := c.c.Read(p.ctx)
			if err != nil {
				return
			}
			c.frames <- wsFrame{typ, data}
		}
	}()
	return c
}

func (c *client) send(msg string) {
	c.p.t.Helper()
	if err := c.c.Write(c.p.ctx, websocket.MessageText, []byte(msg)); err != nil {
		c.p.t.Fatal(err)
	}
}

// handled returns once the bridge has dealt with everything sent: it answers a ping only on its next read.
func (c *client) handled() {
	c.p.t.Helper()
	if err := c.c.Ping(c.p.ctx); err != nil {
		c.p.t.Fatalf("the bridge did not answer a ping: %v", err)
	}
}

type joined struct {
	Type       string         `json:"type"`
	Screen     string         `json:"screen"`
	Scrollback string         `json:"scrollback"`
	Modes      map[string]any `json:"modes"`
	Cursor     struct {
		X, Y int
	} `json:"cursor"`
}

func (c *client) next(what string) wsFrame {
	c.p.t.Helper()
	select {
	case f, ok := <-c.frames:
		if !ok {
			c.p.t.Fatalf("the bridge socket closed before %s", what)
		}
		return f
	case <-c.p.ctx.Done():
		c.p.t.Fatalf("no %s by the deadline", what)
	}
	return wsFrame{}
}

func (c *client) join() joined {
	c.p.t.Helper()
	for {
		f := c.next("a join message")
		if f.typ != websocket.MessageText {
			continue
		}
		var j joined
		if err := json.Unmarshal(f.data, &j); err != nil {
			c.p.t.Fatalf("%s: %v", f.data, err)
		}
		if j.Type == "join" {
			c.got.Reset()
			return j
		}
	}
}

func (c *client) enter() joined {
	c.p.t.Helper()
	c.send(`{"type":"join","cols":100,"rows":30}`)
	return c.join()
}

func (c *client) readUntil(what string, cond func(string) bool) {
	c.p.t.Helper()
	for !cond(c.got.String()) {
		if f := c.next(what); f.typ == websocket.MessageBinary {
			c.got.Write(f.data)
		}
	}
}

// The last browser on a pane leaving, with a close frame or without one, unfocuses it.
func TestTheLastBrowserLeavingSendsFocusOut(t *testing.T) {
	for name, leave := range map[string]func(*client){
		"it closes the socket": func(c *client) { _ = c.c.Close(websocket.StatusNormalClosure, "") },
		"its connection drops": func(c *client) { _ = c.c.CloseNow() },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPaneRig(t)
			p.askFocus()
			c := p.browser()
			c.enter()
			p.awaitFocus("OI", "a joined browser focuses the pane (before it leaves)")
			leave(c)
			p.awaitFocus("OIO", "the last browser leaving sends focus-out")
		})
	}
}

// A browser that joins again lets its old hold on the pane go, so one close still unfocuses it.
func TestABrowserThatJoinsAgainStillSendsFocusOutWhenItLeaves(t *testing.T) {
	p := newPaneRig(t)
	p.askFocus()
	c := p.browser()
	c.enter()
	p.awaitFocus("OI", "a joined browser focuses the pane (before it joins again)")
	c.enter()
	c.handled()
	// Leaving the old hold before taking the new one may blur and refocus; either way the pane ends focused.
	marker := "<rejoined>"
	if err := p.h.SendText(p.ctx, p.pane, marker); err != nil {
		t.Fatalf("SendText(%q): %v", marker, err)
	}
	p.await("the marker "+marker, func() bool { return strings.Contains(p.received(), marker) })
	got := p.focus()
	if p.noFocus && got != "" || !p.noFocus && got != "OI" && got != "OIOI" {
		t.Fatalf("after a second join on the same socket: focus sequences = %q, want the pane left focused", got)
	}
	_ = c.c.CloseNow()
	p.awaitFocus(got+"O", "closing a browser that joined twice sends focus-out")
}

func TestHiddenBrowsersDoNotKeepAPaneFocused(t *testing.T) {
	p := newPaneRig(t)
	p.askFocus()
	first, second := p.browser(), p.browser()
	first.enter()
	p.awaitFocus("OI", "a joined browser focuses the pane (before any is hidden)")
	second.enter()
	second.handled()
	p.stillFocus("OI", "a second browser joining")

	first.send(`{"type":"visible","visible":false}`)
	first.handled()
	p.stillFocus("OI", "one browser hiding while another stays visible")
	second.send(`{"type":"visible","visible":false}`)
	p.awaitFocus("OIO", "every browser on the pane hidden sends focus-out")

	first.send(`{"type":"visible","visible":true}`)
	first.join()
	p.awaitFocus("OIOI", "a browser becoming visible again sends focus-in")
	_ = first.c.CloseNow()
	p.awaitFocus("OIOIO", "the only visible browser leaving sends focus-out while a hidden one stays")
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
	all := counts(s)
	if len(all) == 0 {
		return 0
	}
	return slices.Max(all)
}

// upToCursor is the screen's text before the cursor, which is where the stream takes over.
func upToCursor(j joined) string {
	rows := strings.Split(j.Screen, "\n")
	for len(rows) <= j.Cursor.Y {
		rows = append(rows, "")
	}
	last := []rune(unrow(rows[j.Cursor.Y]))
	return unrow(strings.Join(rows[:j.Cursor.Y], "")) + string(last[:min(j.Cursor.X, len(last))])
}

func TestASecondBrowserGetsItsOwnJoinAndTheStreamFromThere(t *testing.T) {
	p := newPaneRig(t)
	p.askFocus()
	first := p.browser()
	first.enter()
	p.do("count")
	first.readUntil("a screenful of counting", func(out string) bool { return highest(out) >= 1000 })

	second := p.browser()
	j := second.enter()
	at := highest(j.Screen)
	second.readUntil("counting that went on after the second join", func(out string) bool { return highest(j.Screen+out) >= at+100 })
	p.do("stop")
	second.readUntil("the end of the counting", func(out string) bool { return strings.Contains(out, "<end>") })

	if j.Modes["focus"] != !p.noFocus {
		t.Errorf("the second browser's own join has modes %v, want focus %v", j.Modes, !p.noFocus)
	}
	if at < 1000 {
		t.Errorf("the second join's screen reaches only %d, want the pane as it was when this browser joined", at)
	}
	all := counts(unrow(j.Scrollback) + upToCursor(j) + unrow(second.got.String()))
	for i := 1; i < len(all); i++ {
		if all[i] != all[i-1]+1 {
			t.Fatalf("the join then the output counts %d after %d, want each number once and in order", all[i], all[i-1])
		}
	}

	// Its own hold on the pane: the first browser leaving does not unfocus it.
	_ = first.c.CloseNow()
	p.await("the bridge to drop the first browser", func() bool { return p.watching() == 1 })
	p.stillFocus("OI", "the first of two browsers leaving")
	_ = second.c.CloseNow()
	p.awaitFocus("OIO", "the last of two browsers leaving sends focus-out")
}

func TestJoinSaysWhetherThePaneAskedForFocusReporting(t *testing.T) {
	for _, want := range []bool{true, false} {
		t.Run(strconv.FormatBool(want), func(t *testing.T) {
			p := newPaneRig(t)
			if want {
				p.askFocus()
			}
			got, present := p.browser().enter().Modes["focus"]
			if want && p.noFocus {
				want = false // tmux cannot say which panes asked
			}
			if !present || got != want {
				t.Errorf("join's modes.focus = %v (present %v), want %v", got, present, want)
			}
		})
	}
}
