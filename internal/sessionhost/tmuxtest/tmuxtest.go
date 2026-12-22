// Package tmuxtest is a tmux that a test can break on one socket, and a short directory for a test's tmux servers that
// no server under it outlives.
package tmuxtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

// Fake runs the real tmux, and only on a socket under its test's home.
type Fake struct {
	Path string

	t       testing.TB
	mu      sync.Mutex
	armed   []string
	reached map[string]chan struct{}
	notify  []*os.File
}

// The loops end with the home, so a test that fails leaves no script behind.
const script = `#!/bin/sh
home=@HOME@
sock=
prev=
for a in "$@"; do
	if [ "$prev" = -S ]; then sock=$a; break; fi
	prev=$a
done
case "$sock" in
"$home"/*) ;;
*) echo "tmuxtest: refusing the socket '$sock'" >&2; exit 1 ;;
esac
printf '%s\n' "$*" >>"$sock.calls"
if [ -e "$sock.fail" ]; then cat "$sock.fail" >&2; exit 1; fi
if [ -e "$sock.linger" ]; then
	(while [ -d "$home" ] && [ ! -e "$sock.gate" ]; do sleep 0.05; done) &
	exit 0
fi
# A hang's sleeps keep off the call's pipes, so killing a hung call frees them at once.
if [ -e "$sock.hang" ]; then
	: >"$sock.blocked"
	while [ -d "$home" ] && [ ! -e "$sock.gate" ]; do sleep 0.05 </dev/null >/dev/null 2>&1; done
fi
for a in "$@"; do
	if [ -f "$sock.fail-$a" ]; then cat "$sock.fail-$a" >&2; exit 1; fi
	if [ -f "$sock.once-$a" ]; then cat "$sock.once-$a" >&2; rm -f "$sock.once-$a"; exit 1; fi
	if [ -e "$sock.hang-$a" ]; then
		: >"$sock.blocked"
		echo x >>"$sock.attempts-$a"
		if [ -p "$sock.notify" ]; then echo x >"$sock.notify"; fi
		while [ -d "$home" ] && [ ! -e "$sock.gate" ]; do sleep 0.05 </dev/null >/dev/null 2>&1; done
	fi
done
if [ -e "$sock.mute" ]; then
	case " $* " in *" -C "*)
		: >"$sock.blocked"
		while [ -d "$home" ] && [ ! -e "$sock.gate" ]; do sleep 0.05 </dev/null >/dev/null 2>&1; done ;;
	esac
fi
exec @TMUX@ "$@"
`

// New writes the script, named tmux so that it can lead PATH, under home, which must be short enough for a socket.
func New(t testing.TB, home string) *Fake {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	f := &Fake{t: t, Path: filepath.Join(home, "fake", "tmux")}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.NewReplacer("@HOME@", quote(home), "@TMUX@", quote(real)).Replace(script)
	testexe.Write(t, f.Path, body)
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, sock := range f.armed {
			_ = os.WriteFile(sock+".gate", nil, 0o600)
		}
		// Removed first, so a call that reaches a hang after this finds no fifo to block on.
		for _, n := range f.notify {
			_ = os.Remove(n.Name())
			_ = n.Close()
		}
	})
	return f
}

func (f *Fake) arm(sock, suffix, content string) {
	f.t.Helper()
	f.mu.Lock()
	f.armed = append(f.armed, sock)
	f.mu.Unlock()
	if err := os.WriteFile(sock+suffix, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// Fail makes every call on sock exit 1 with stderr.
func (f *Fake) Fail(sock, stderr string) { f.t.Helper(); f.arm(sock, ".fail", stderr+"\n") }

// Linger makes a call on sock succeed while a child holds its pipes until Release.
func (f *Fake) Linger(sock string) { f.t.Helper(); f.arm(sock, ".linger", "") }

// Mute holds only control mode on sock until Release: the server answers a probe, and its first read never lands.
func (f *Fake) Mute(sock string) { f.t.Helper(); f.arm(sock, ".mute", "") }

// FailCommand is Fail for the calls on sock that run command.
func (f *Fake) FailCommand(sock, command, stderr string) {
	f.t.Helper()
	f.arm(sock, ".fail-"+command, stderr+"\n")
}

// FailCommandOnce is FailCommand for only the next call on sock that has command among its arguments.
func (f *Fake) FailCommandOnce(sock, command, stderr string) {
	f.t.Helper()
	f.arm(sock, ".once-"+command, stderr+"\n")
}

// HangCommand is Hang for the calls on sock that run command.
func (f *Fake) HangCommand(sock, command string) {
	f.t.Helper()
	f.arm(sock, ".hang-"+command, "")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reached[sock] != nil {
		return
	}
	// Opened for reading and writing, so the fake's write never waits for a reader and the test's read never polls.
	if out, err := exec.Command("mkfifo", sock+".notify").CombinedOutput(); err != nil {
		f.t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	n, err := os.OpenFile(sock+".notify", os.O_RDWR, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	f.notify = append(f.notify, n)
	if f.reached == nil {
		f.reached = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	f.reached[sock] = ch
	go func() {
		var b [1]byte
		if _, err := n.Read(b[:]); err == nil {
			close(ch)
		}
	}()
}

// Reached is closed when a call first blocks on a command HangCommand armed on sock, so a test waits on it instead of
// polling Blocked. Arm sock with HangCommand first.
func (f *Fake) Reached(sock string) <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reached[sock]
}

// Attempts is how many calls on sock ran command while it was hung.
func (f *Fake) Attempts(sock, command string) int {
	b, _ := os.ReadFile(sock + ".attempts-" + command)
	return strings.Count(string(b), "\n")
}

// Calls is every call on sock, in order, as its arguments joined by spaces.
func (f *Fake) Calls(sock string) []string {
	b, _ := os.ReadFile(sock + ".calls")
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// Hang holds every call on sock until Release.
func (f *Fake) Hang(sock string) { f.t.Helper(); f.arm(sock, ".hang", "") }

func (f *Fake) Release(sock string) {
	f.t.Helper()
	if err := os.WriteFile(sock+".gate", nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// Blocked is whether a call has reached a hung sock.
func (f *Fake) Blocked(sock string) bool {
	_, err := os.Stat(sock + ".blocked")
	return err == nil
}

// Released is whether Release was called, so a call that returned first did not wait on sock.
func (f *Fake) Released(sock string) bool {
	_, err := os.Stat(sock + ".gate")
	return err == nil
}
