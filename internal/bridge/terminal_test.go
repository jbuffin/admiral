// What a browser gets from a terminal on real tmux: the join, the sizes and the setup terminal's start.
package bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

type rig struct {
	t               *testing.T
	ctx             context.Context // the one deadline every wait runs to
	tmux, sock, dir string
	version         string // what tmux -V says after "tmux ", e.g. "3.4"
}

func newRig(t *testing.T) *rig {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	// The bridge passes TMUX through, so a test run from inside tmux must not hand it on.
	for _, k := range []string{"TMUX", "TMUX_PANE"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	dir := tmuxtest.Dir(t, "shbr")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	r := &rig{t: t, ctx: ctx, tmux: tmux, sock: filepath.Join(dir, "tmux.sock"), dir: dir}
	v, err := exec.Command(tmux, "-V").Output()
	if err != nil {
		t.Fatal(err)
	}
	r.version = strings.TrimSpace(strings.TrimPrefix(string(v), "tmux "))
	return r
}

func (r *rig) run(env []string, args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(r.ctx, r.tmux, append([]string{"-f", "/dev/null", "-S", r.sock}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// script writes a pane's program; $T is the rig's tmux, for signaling the test with wait-for.
func (r *rig) script(name, body string) string {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	body = "#!/bin/sh\nT=\"" + r.tmux + " -f /dev/null -S " + r.sock + "\"\n" + body
	testexe.Write(r.t, path, body)
	return path
}

// host runs a SessionHost whose station is the rig's server.
func (r *rig) host() sessionhost.SessionHost {
	r.t.Helper()
	h := sessionhost.Start(r.dir, func() []string { return nil })
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	r.t.Cleanup(func() {
		cancel()
		<-done
		_ = exec.Command(r.tmux, "-S", r.sock, "kill-server").Run()
	})
	select {
	case <-h.Ready():
	case <-r.ctx.Done():
		r.t.Fatal("the host was not ready by the deadline")
	}
	return h
}

func (r *rig) serve(s *Service) string {
	r.t.Helper()
	mux := http.NewServeMux()
	s.Routes(mux)
	srv := httptest.NewServer(mux)
	r.t.Cleanup(func() {
		stopped, stop := context.WithCancel(context.Background())
		stop()
		s.Run(stopped)
		srv.Close()
	})
	return srv.URL
}

type message struct {
	Type       string `json:"type"`
	Screen     string `json:"screen"`
	Scrollback string `json:"scrollback"`
	Cursor     struct {
		X, Y    int
		Visible bool
	} `json:"cursor"`
	Modes struct {
		Alternate         bool `json:"alternate"`
		ApplicationCursor bool `json:"application_cursor"`
		BracketedPaste    bool `json:"bracketed_paste"`
		Mouse             bool `json:"mouse"`
	} `json:"modes"`
	Size struct{ Cols, Rows int } `json:"size"`
	Cols int                      `json:"cols"`
	Rows int                      `json:"rows"`
}

type terminal struct {
	r *rig
	c *websocket.Conn
}

func (w terminal) send(msg string) {
	w.r.t.Helper()
	if err := w.c.Write(w.r.ctx, websocket.MessageText, []byte(msg)); err != nil {
		w.r.t.Fatal(err)
	}
}

func (r *rig) dial(url string) terminal {
	r.t.Helper()
	c, _, err := websocket.Dial(r.ctx, "ws"+strings.TrimPrefix(url, "http")+"/ws/bridge/ship", nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = c.CloseNow() })
	c.SetReadLimit(1 << 20)
	return terminal{r, c}
}

// until reads past output and other messages to the first one that matches.
func (w terminal) until(what string, match func(message) bool) message {
	w.r.t.Helper()
	var seen []string
	for {
		typ, data, err := w.c.Read(w.r.ctx)
		if err != nil {
			w.r.t.Fatalf("no %s: %v; got %q", what, err, seen)
		}
		if typ != websocket.MessageText {
			continue
		}
		var m message
		if err := json.Unmarshal(data, &m); err != nil {
			w.r.t.Fatalf("%s: %v", data, err)
		}
		if match(m) {
			return m
		}
		seen = append(seen, string(data))
	}
}

func (w terminal) size(cols, rows int) {
	w.r.t.Helper()
	w.until("size message", func(m message) bool { return m.Type == "size" && m.Cols == cols && m.Rows == rows })
}

func (w terminal) join() message {
	w.r.t.Helper()
	return w.until("join", func(m message) bool { return m.Type == "join" })
}

func lines(s string) []string {
	out := strings.Split(s, "\n")
	for i := range out {
		out[i] = strings.TrimRight(out[i], " ")
	}
	return out
}

// The join's screen, scrollback, modes and size each come from their own command's reply.
func TestTerminalJoinAndSizes(t *testing.T) {
	r := newRig(t)
	// The cursor position report arrives only once tmux has taken everything printed before it.
	pane := r.script("pane.sh", `i=1; while [ $i -le 60 ]; do echo line-$i; i=$((i+1)); done
printf '\033[?1h\033[?2004h\033[?1000h'
echo printed
stty -icanon -echo min 1 time 0
printf '\033[6n'
while [ "$(dd bs=1 count=1 2>/dev/null)" != R ]; do :; done
$T wait-for -S printed
exec cat
`)
	r.run(nil, "new-session", "-d", "-s", "ship", "-x", "90", "-y", "20", pane)
	r.run(nil, "wait-for", "printed")

	s := New(r.sock, oneShip{})
	s.Host = r.host()
	url := r.serve(s)
	w := r.dial(url)
	w.send(`{"type":"join","cols":100,"rows":30}`)
	j := w.join()
	if j.Size.Cols != 100 || j.Size.Rows != 30 {
		t.Errorf("join size = %+v, want the browser's 100x30", j.Size)
	}
	screen, history := lines(j.Screen), lines(j.Scrollback)
	if !slices.Contains(screen, "line-60") || !slices.Contains(screen, "printed") || slices.Contains(screen, "line-1") {
		t.Errorf("screen should hold the last lines only: %q", j.Screen)
	}
	if !slices.Contains(history, "line-1") || slices.Contains(history, "line-60") {
		t.Errorf("scrollback should hold the early lines only: %q", j.Scrollback)
	}
	if j.Cursor.X != 0 || !j.Cursor.Visible || j.Cursor.Y < 1 || j.Cursor.Y >= len(screen) || screen[j.Cursor.Y-1] != "printed" {
		t.Errorf("cursor = %+v, want visible at the start of the line after the last one printed", j.Cursor)
	}
	// Before 3.7 tmux has no bracket_paste_flag, so a join cannot say the pane turned bracketed paste on.
	wantPaste := sessionhost.TmuxAtLeast(r.version, 3, 7)
	if j.Modes.Alternate || !j.Modes.ApplicationCursor || j.Modes.BracketedPaste != wantPaste || !j.Modes.Mouse {
		t.Errorf("modes = %+v on tmux %s, want application cursor and mouse, and bracketed paste %v", j.Modes, r.version, wantPaste)
	}

	w.send(`{"type":"resize","cols":101,"rows":31}`)
	w.size(101, 31)
	other := r.dial(url)
	other.send(`{"type":"join","cols":77,"rows":22}`)
	w.size(77, 22)
	w.send(`{"type":"active"}`)
	w.size(101, 31)

	w.send(`{"type":"visible","visible":false}`)
	other.send(`{"type":"resize","cols":88,"rows":25}`)
	other.size(88, 25)
	w.send(`{"type":"visible","visible":true}`)
	j = w.join()
	if j.Size.Cols != 88 || j.Size.Rows != 25 {
		t.Errorf("a rejoin on becoming visible has size %+v, want the window's 88x25 and no resize", j.Size)
	}
	if !slices.Contains(lines(j.Screen), "line-60") || !slices.Contains(lines(j.Scrollback), "line-1") {
		t.Errorf("rejoin screen %q, scrollback %q", j.Screen, j.Scrollback)
	}
}

// A tmux server that outlived an earlier Admiral must not hand setup that one's environment.
func TestSetupTerminalStartsOnceWithItsOwnEnvironment(t *testing.T) {
	for name, claude := range map[string]string{"Admiral has no Claude folder": "", "Admiral has a Claude folder": "/admiral/claude"} {
		t.Run(name, func(t *testing.T) { setupTerminalStartsOnce(t, claude) })
	}
}

func setupTerminalStartsOnce(t *testing.T, claude string) {
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	if claude == "" {
		if err := os.Unsetenv("CLAUDE_CONFIG_DIR"); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t)
	stale := []string{"ADMIRAL_HOME=/stale", "HOME=/stale", "PATH=/usr/bin:/bin", "CLAUDE_CONFIG_DIR=/stale"}
	r.run(stale, "new-session", "-d", "-s", "other", "exec cat")

	record := filepath.Join(r.dir, "record")
	exe := r.script("admiral", `printf '%s\n' "args=$*" "ADMIRAL_HOME=$ADMIRAL_HOME" "ADMIRAL_SETUP_TERMINAL=$ADMIRAL_SETUP_TERMINAL" \
	"HOME=$HOME" "PATH=$PATH" "claude=${CLAUDE_CONFIG_DIR-unset}" "size=$(stty size)" "pid=$$" >>`+record+`
$T wait-for -S setup-ran
exec cat
`)
	home, path := filepath.Join(r.dir, "home"), r.dir+":"+os.Getenv("PATH")
	testexe.SetHome(t, filepath.Join(r.dir, "user"))
	t.Setenv("PATH", path)
	s := New(r.sock, oneShip{})
	s.Host, s.Setup = r.host(), &SetupCommand{Exe: exe, Home: home}
	url := r.serve(s)

	start := func() {
		t.Helper()
		req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, url+"/api/setup", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"running":true}` {
			t.Fatalf("POST /api/setup = %d %s, want 200 running", res.StatusCode, body)
		}
	}
	start()
	r.run(nil, "wait-for", "setup-ran")
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	pid := r.run(nil, "display-message", "-p", "-t", "=_setup:", "#{pane_pid}")
	want := []string{"args=setup", "ADMIRAL_HOME=" + home, "ADMIRAL_SETUP_TERMINAL=1",
		"HOME=" + filepath.Join(r.dir, "user"), "PATH=" + path, "claude=" + cmp.Or(claude, "unset"), "size=30 100", "pid=" + pid}
	if got := lines(strings.TrimSpace(string(data))); !slices.Equal(got, want) {
		t.Errorf("setup ran with %q, want %q", got, want)
	}

	// Starting a second session under the name would fail, so 200 means the first one was joined.
	start()
	if again := r.run(nil, "display-message", "-p", "-t", "=_setup:", "#{pane_pid}"); again != pid {
		t.Errorf("the setup terminal's process changed from %s to %s", pid, again)
	}
}
