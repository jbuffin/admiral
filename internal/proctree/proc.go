package proctree

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ListenersOnPort reads a /proc tree (root is "/proc" on Linux) for the processes holding a TCP socket that listens
// on the port. proc(5) documents the files: net/tcp and net/tcp6 list sockets with a hex local port, state 0A for
// listening and an inode, and /proc/<pid>/fd/* are symlinks named socket:[inode] for a process's sockets.
func ListenersOnPort(root string, port int) []int {
	inodes := map[string]bool{}
	for _, table := range []string{"net/tcp", "net/tcp6"} {
		b, err := os.ReadFile(filepath.Join(root, table))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" {
				continue
			}
			i := strings.LastIndexByte(f[1], ':')
			if i < 0 {
				continue
			}
			if p, err := strconv.ParseInt(f[1][i+1:], 16, 32); err != nil || int(p) != port {
				continue
			}
			inodes[f[9]] = true
		}
	}
	if len(inodes) == 0 {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join(root, e.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(root, e.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			if inodes[strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")] {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// ParentFromProc reads a process's parent from <root>/<pid>/stat, for DescendsFrom on a machine that may have no ps.
// The name field is in parentheses and may hold any character, so the fields are counted from its last ")".
func ParentFromProc(root string) func(int) (int, bool) {
	return func(pid int) (int, bool) {
		b, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "stat"))
		if err != nil {
			return 0, false
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			return 0, false
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 2 {
			return 0, false
		}
		n, err := strconv.Atoi(f[1])
		return n, err == nil
	}
}
