package sessionhost

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// errRefusing is a socket that refuses a connection while its server still runs. It is never read as "no server":
// a stuck server whose backlog is full looks just like that, and a start would orphan it with its ships.
var errRefusing error = &stalledError{server: "tmux server"}

// refusedText is what a tmux client prints for a refused connection.
func refusedText(out string) bool {
	return strings.Contains(out, "no server running on") || strings.Contains(out, "(Connection refused)")
}

// stillServed is errRefusing when a live process serves socket, or when that cannot be told.
func stillServed(socket string) error {
	if _, err := os.Lstat(socket); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := listProcesses(ctx)
	if err != nil || serverIn(string(out), os.Getuid(), socket) {
		return errRefusing
	}
	return nil
}

// startRefused is stillServed for a socket that now refuses a connection, asked before a call that may start a server.
func startRefused(socket string) error {
	conn, err := net.Dial("unix", socket)
	switch {
	case err == nil:
		_ = conn.Close()
	case errors.Is(err, syscall.ECONNREFUSED):
		return stillServed(socket)
	case errors.Is(err, syscall.EAGAIN): // Linux's full backlog
		return errRefusing
	}
	return nil
}

var listProcesses = func(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "ps", "-A", "-ww", "-o", "uid=,stat=,tty=,args=").Output()
}

// serverIn finds the tmux server of socket among uid's processes: it keeps the arguments of the client that started
// it, or names the socket in its title, and unlike a client it leads a session that has no terminal.
func serverIn(ps string, uid int, socket string) bool {
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != strconv.Itoa(uid) || !strings.Contains(f[1], "s") || strings.HasPrefix(f[1], "Z") || strings.Trim(f[2], "?") != "" {
			continue
		}
		args := line
		for _, field := range f[:3] {
			_, args, _ = strings.Cut(args, field)
		}
		if namesSocket(strings.TrimSpace(args), socket) {
			return true
		}
	}
	return false
}

func namesSocket(args, socket string) bool {
	if _, title, ok := strings.Cut(args, "server ("); ok {
		if end := strings.LastIndex(title, ")"); end >= 0 && sameFile(title[:end], socket) {
			return true
		}
	}
	_, rest, ok := strings.Cut(args, " -S ")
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
