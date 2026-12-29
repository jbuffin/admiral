package sessionhost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// errRefusing is a socket that refuses a connection while its server still runs. It is never read as "no server":
// a stuck server whose backlog is full looks just like that, and a start would orphan it with its ships.
var errRefusing = errors.New("the socket refuses a connection while its server runs")

// refusedText is what a tmux client prints for a refused connection.
func refusedText(out string) bool {
	return strings.Contains(out, "no server running on") || strings.Contains(out, "(Connection refused)")
}

func refusedError(socket string, process int) error {
	return &stalledError{server: "tmux server on " + socket, refusing: true, process: process}
}

// stillServed refuses when a live process serves socket, or when that cannot be told. served says its server was
// still starting and has since taken a connection.
func stillServed(caller context.Context, socket string) (served bool, err error) {
	if _, err := os.Lstat(socket); err != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(caller, 5*time.Second)
	defer cancel()
	pid := 0
	if out, err := listProcesses(ctx); err == nil {
		if pid = serverIn(string(out), os.Getuid(), socket); pid == 0 {
			return false, nil
		}
	}
	// tmux holds this lock from before it starts a server until the server listens, so a refusal is judged only after.
	select {
	case <-lockFree(socket + ".lock"):
	case <-ctx.Done():
	}
	conn, err := net.Dial("unix", socket)
	switch {
	case err == nil:
		_ = conn.Close()
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	}
	// A caller that gave up cut the wait short, so nothing is known about the server.
	if caller.Err() != nil {
		return false, fmt.Errorf("waiting for the tmux server on %s: %w", socket, context.Cause(caller))
	}
	return false, refusedError(socket, pid)
}

// afterRefusal judges a refused client: again says its server was only starting, so the call is made once more.
func afterRefusal(ctx context.Context, socket string, retried bool) (again bool, err error) {
	served, err := stillServed(ctx, socket)
	if served && retried {
		return false, refusedError(socket, 0)
	}
	return served, err
}

// guardStart is asked before a call that may start a server. served says one took a connection, so the call must not
// start another: the asking may have used the last place in its backlog, and tmux replaces a socket that refuses.
func guardStart(ctx context.Context, socket string) (served bool, err error) {
	conn, err := net.Dial("unix", socket)
	switch {
	case err == nil:
		_ = conn.Close()
		return true, nil
	case errors.Is(err, syscall.ECONNREFUSED):
		return stillServed(ctx, socket)
	case errors.Is(err, syscall.EAGAIN): // Linux's full backlog
		return false, refusedError(socket, 0)
	}
	return false, nil
}

// lockFree is where a test holds a call that waits for a starting server.
var lockFree = flockFree

// psLocale keeps ps from escaping the bytes of a path that is not ASCII.
func psLocale() string {
	if runtime.GOOS == "darwin" {
		return "en_US.UTF-8"
	}
	return "C.UTF-8"
}

var listProcesses = func(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "ps", "-A", "-ww", "-o", "pid=,uid=,stat=,tty=,args=")
	cmd.Env = append(clientEnv("LC_ALL"), "LC_ALL="+psLocale())
	return cmd.Output()
}

// serverIn is the process id of socket's tmux server among uid's processes, 0 for none: it keeps the arguments of the
// client that started it, or names the socket in its title, and unlike a client it leads a session that has no terminal.
func serverIn(ps string, uid int, socket string) int {
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[1] != strconv.Itoa(uid) || !strings.Contains(f[2], "s") || strings.HasPrefix(f[2], "Z") || strings.Trim(f[3], "?") != "" {
			continue
		}
		args := line
		for _, field := range f[:4] {
			_, args, _ = strings.Cut(args, field)
		}
		if namesSocket(strings.TrimSpace(args), socket) {
			pid, _ := strconv.Atoi(f[0])
			return pid
		}
	}
	return 0
}

func namesSocket(args, socket string) bool {
	if title, ok := strings.CutPrefix(args, "tmux: server ("); ok {
		end := strings.LastIndex(title, ")")
		return end >= 0 && sameFile(title[:end], socket)
	}
	program, options, ok := strings.Cut(args, " -")
	if !ok || filepath.Base(program) != "tmux" {
		return false
	}
	// Only the first -S is tmux's own; a later one belongs to the command it runs.
	_, rest, ok := strings.Cut(" -"+options, " -S ")
	if !ok {
		return false
	}
	// A path may hold spaces, so it is tried up to each one.
	words := strings.Split(rest, " ")
	for i := range words {
		if sameFile(strings.Join(words[:i+1], " "), socket) {
			return true
		}
	}
	return false
}
