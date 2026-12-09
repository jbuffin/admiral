package sessionhost

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// startMarkedServer runs a tmux server on sock whose one session is named name.
func startMarkedServer(t *testing.T, tmux, sock, name string) {
	t.Helper()
	if out, err := exec.Command(tmux, "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", name, "sleep", "60").CombinedOutput(); err != nil {
		t.Fatalf("new-session %s: %v\n%s", name, err, out)
	}
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
}

// clearServerVars removes every variable a tmux client could pick a server from, so only the test's own choice is left.
func clearServerVars(t *testing.T) {
	t.Helper()
	for _, k := range []string{"TMUX", "TMUX_PANE", "ADMIRAL_TMUX_SOCKET", "ADMIRAL_PANE"} {
		t.Setenv(k, "")
	}
}

// The in-pane readers and writers name the server by ADMIRAL_TMUX_SOCKET, with $TMUX as the fallback for old ships.
func TestInPaneCallsPickTheirServer(t *testing.T) {
	tmux := needTmux(t)
	t.Setenv("PATH", filepath.Dir(tmux)+string(os.PathListSeparator)+os.Getenv("PATH"))
	read := func() string {
		out, err := ReadCurrent("display-message", "-p", "#{session_name}")
		if err != nil {
			return "error: " + err.Error()
		}
		return out
	}

	t.Run("ADMIRAL_TMUX_SOCKET names the server", func(t *testing.T) {
		clearServerVars(t)
		t.Setenv("TMUX_TMPDIR", shortDir(t))
		dir, sock := tmuxRig(t, tmux)
		startMarkedServer(t, tmux, sock, "named")
		t.Setenv("ADMIRAL_TMUX_SOCKET", sock)
		if got := read(); got != "named" {
			t.Errorf("ReadCurrent with ADMIRAL_TMUX_SOCKET = %s answered %q, want the session of that server", sock, got)
		}
		if err := WriteCurrent([]string{"set-option", "-g", "@probe", "yes"}); err != nil {
			t.Errorf("WriteCurrent with ADMIRAL_TMUX_SOCKET: %v", err)
		}
		if out, _ := exec.Command(tmux, "-S", sock, "show-options", "-gv", "@probe").Output(); strings.TrimSpace(string(out)) != "yes" {
			t.Errorf("the write did not reach the server in %s", dir)
		}
	})

	t.Run("ADMIRAL_TMUX_SOCKET wins over TMUX", func(t *testing.T) {
		clearServerVars(t)
		t.Setenv("TMUX_TMPDIR", shortDir(t))
		_, named := tmuxRig(t, tmux)
		_, other := tmuxRig(t, tmux)
		startMarkedServer(t, tmux, named, "named")
		startMarkedServer(t, tmux, other, "other")
		t.Setenv("ADMIRAL_TMUX_SOCKET", named)
		t.Setenv("TMUX", other+",1,0")
		if got := read(); got != "named" {
			t.Errorf("ReadCurrent answered %q, want the ADMIRAL_TMUX_SOCKET server's session", got)
		}
	})

	t.Run("TMUX is the fallback for a ship launched before ADMIRAL_TMUX_SOCKET", func(t *testing.T) {
		clearServerVars(t)
		t.Setenv("TMUX_TMPDIR", shortDir(t))
		_, sock := tmuxRig(t, tmux)
		startMarkedServer(t, tmux, sock, "old")
		t.Setenv("TMUX", sock+",1,0")
		if got := read(); got != "old" {
			t.Errorf("ReadCurrent with only TMUX answered %q, want the session of its server", got)
		}
	})

	t.Run("with neither set no server is reached", func(t *testing.T) {
		clearServerVars(t)
		tmpdir, _ := tmuxRig(t, tmux) // short, for the socket path limit
		t.Setenv("TMUX_TMPDIR", tmpdir)
		// A server a bare tmux would find: the default socket under TMUX_TMPDIR.
		decoy := filepath.Join(tmpdir, "tmux-"+strconv.Itoa(os.Getuid()), "default")
		if err := os.MkdirAll(filepath.Dir(decoy), 0o700); err != nil {
			t.Fatal(err)
		}
		startMarkedServer(t, tmux, decoy, "decoy")
		if got := read(); !strings.HasPrefix(got, "error:") {
			t.Errorf("ReadCurrent with no server named answered %q, want an error and no tmux call", got)
		}
		if err := WriteCurrent([]string{"set-option", "-g", "@probe", "yes"}); err == nil {
			t.Errorf("WriteCurrent with no server named succeeded, want an error")
		}
		if out, _ := exec.Command(tmux, "-S", decoy, "show-options", "-gv", "@probe").Output(); strings.TrimSpace(string(out)) == "yes" {
			t.Errorf("the write reached the default server under TMUX_TMPDIR")
		}
	})
}

// shortDir is a short-pathed directory, since a Unix socket path is limited on macOS.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, _ := tmuxRig(t, "tmux")
	return dir
}
