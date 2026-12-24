package codexlive

import "testing"

func TestAWindowsStartCommandKeepsThePathsBackslashes(t *testing.T) {
	const sock = `C:\Users\dory\AppData\Local\admiral\cx\0123456789ab.sock`
	for name, c := range map[string]struct {
		goos, cmd, sock string
		want            bool
	}{
		"unquoted":           {"windows", `admiral.exe codex-pane --socket ` + sock + ` -- codex.exe`, sock, true},
		"double-quoted":      {"windows", `"C:\a b\admiral.exe" "codex-pane" "--socket" "` + sock + `" "--" "codex.exe"`, sock, true},
		"single-quoted":      {"windows", `'admiral.exe' 'codex-pane' '--socket' '` + sock + `' '--' 'codex.exe'`, sock, true},
		"another socket":     {"windows", `admiral.exe codex-pane --socket C:\other.sock -- codex.exe`, sock, false},
		"Unix escapes stand": {"linux", `admiral codex-pane --socket /tmp/a\ b.sock -- codex`, "/tmp/a b.sock", true},
	} {
		if got := namesSocket(c.goos, c.cmd, c.sock); got != c.want {
			t.Errorf("%s: namesSocket = %v, want %v", name, got, c.want)
		}
	}
}
