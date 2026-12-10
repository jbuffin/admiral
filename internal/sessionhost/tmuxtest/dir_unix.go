//go:build unix

package tmuxtest

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// exitBound is how long a killed tmux server, or a pane it left, has to exit before it counts as one that outlived
// the test. It bounds a failure, never a passing run: a server that exits is seen at once.
var exitBound = 10 * time.Second

// Dir makes a short directory under /tmp for the test's tmux servers (a socket path past 104 bytes cannot be bound
// on macOS, and t.TempDir's are longer). Every server with a socket under it is killed when the test ends, and the
// test fails if one outlives that; a leash kills them as well if the test process dies before its cleanup runs.
// Register Dir before anything that runs a tmux client in the background (see Go), since cleanups run last first.
func Dir(t testing.TB, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewLeash(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, s := range Reap(dir) {
			t.Errorf("a tmux server outlived the test's teardown and was killed: %s", s)
		}
		if left := Survivors(dir); len(left) > 0 {
			t.Errorf("tmux processes under %s are still running after teardown: %v", dir, left)
		}
		_ = os.RemoveAll(dir)
		l.Release()
	})
	return dir
}

// Leash kills the tmux servers under its directory, and the processes Hold named there, if the process that made it
// dies before it calls Release.
//
// A tmux server daemonizes, so nothing ends it when the test that started it ends. A test killed before its cleanup
// runs (go test's -timeout, a ^C, a shell that kills the run) used to leave its servers behind for good, each with
// Admiral's _admiral session running tail -f /dev/null. The leash is a process in a session of its own that waits on a
// pipe the test process holds; the kernel closes the pipe when the test process dies, however it dies.
type Leash struct {
	w    *os.File // the leash reads the other end; a close with no "done" first means this process died
	cmd  *exec.Cmd
	once bool
}

// leashScript runs in a session of its own, so a kill sent to the test's process group does not reach it.
//
//go:embed leash.sh
var leashScript string

// NewLeash starts a leash on dir. Call Release when the directory's servers have been dealt with.
func NewLeash(dir string) (*Leash, error) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		tmux = "tmux"
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", "-c", leashScript, "tmuxtest-leash", dir, tmux)
	cmd.Stdin = r
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	_ = r.Close()
	return &Leash{w: w, cmd: cmd}, nil
}

// Hold has the leash on dir kill pid too if the test process dies: a process the test started that would start a
// server again once the leash killed it, such as an Admiral. argv0 is what the process was started as; the leash
// kills pid only while its command line still begins with it.
func Hold(dir string, pid int, argv0 string) error {
	f, err := os.OpenFile(filepath.Join(dir, ".leash-pids"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%d\t%s\n", pid, argv0)
	return errors.Join(err, f.Close())
}

// Release tells the leash the test cleaned up after itself, and waits for it to exit.
func (l *Leash) Release() {
	if l.once {
		return
	}
	l.once = true
	_, _ = l.w.WriteString("done\n")
	_ = l.w.Close()
	_ = l.cmd.Wait()
}

// Reap kills every tmux server with a socket under dir, and waits for it to exit. It returns a line for each server
// kill-server did not end, which it killed by pid: one whose socket was gone, say, or one started after the kill.
func Reap(dir string) []string {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		tmux = "tmux"
	}
	// Every socket, not only those whose server lists a session: a server with exit-empty off can have none.
	for _, sock := range sockets(dir) {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
	}
	// A server kill-server reached exits at once; one still there when the bound is up was out of its reach.
	var leaked []string
	for _, p := range Survivors(dir) {
		if waitExit(p.Pid, exitBound) {
			continue
		}
		leaked = append(leaked, p.String())
		// SIGTERM first: tmux then hangs up its panes, which a server killed outright leaves running.
		_ = syscall.Kill(p.Pid, syscall.SIGTERM)
		if !waitExit(p.Pid, exitBound) {
			_ = syscall.Kill(p.Pid, syscall.SIGKILL)
		}
	}
	return leaked
}

// Proc is a process found by Survivors.
type Proc struct {
	Pid     int
	Command string
}

func (p Proc) String() string { return fmt.Sprintf("pid %d: %s", p.Pid, p.Command) }

// Survivors lists the detached processes (parent pid 1) whose command line names a socket under dir with -S: a tmux
// server, which detaches itself, or a pane a dead server left. A tmux client the test still runs is its child, so it
// is not listed.
func Survivors(dir string) []Proc {
	out, err := exec.Command("ps", "-axo", "ppid=,pid=,command=").Output()
	if err != nil {
		return nil
	}
	needles := []string{"-S " + dir + "/"}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		needles = append(needles, "-S "+real+"/")
	}
	if strings.HasPrefix(dir, "/tmp/") {
		needles = append(needles, "-S /private"+dir+"/")
	}
	var procs []Proc
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 || f[0] != "1" {
			continue
		}
		pid, err := strconv.Atoi(f[1])
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmd := strings.Join(f[2:], " ")
		if slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(cmd, n) }) {
			procs = append(procs, Proc{Pid: pid, Command: cmd})
		}
	}
	return procs
}

func sockets(dir string) []string {
	var socks []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSocket != 0 {
			socks = append(socks, path)
		}
		return nil
	})
	return socks
}
