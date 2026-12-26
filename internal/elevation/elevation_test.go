// Tests of who counts as elevated and which commands an elevated run may use.
package elevation

import (
	"strings"
	"testing"
)

func TestOnlyAWindowsElevatedTokenOrAMacRootUserCountsAsElevated(t *testing.T) {
	for _, c := range []struct {
		name  string
		goos  string
		euid  int
		token bool
		want  bool
	}{
		{"root on a Mac", "darwin", 0, false, true},
		{"a user on a Mac", "darwin", 501, false, false},
		// Containers run Admiral as root.
		{"root on Linux", "linux", 0, false, false},
		// Windows has no user ids, so Geteuid answers -1.
		{"an elevated token on Windows", "windows", -1, true, true},
		{"a standard token on Windows", "windows", -1, false, false},
	} {
		if got := Elevated(c.goos, c.euid, c.token); got != c.want {
			t.Errorf("%s: Elevated(%q, %d, %v) = %v, want %v", c.name, c.goos, c.euid, c.token, got, c.want)
		}
	}
}

func TestAnElevatedRunIsRefusedAndToldWhatToDoInstead(t *testing.T) {
	for _, args := range [][]string{
		{}, {""}, {"--listen", "127.0.0.1:7420"}, {"--no-such-flag"}, {"serve"},
		{"setup"}, {"doctor"}, {"ships"}, {"nonsense"},
		{"hook", "PreToolUse"}, {"guard", "pretooluse"}, {"ship-note"}, {"statusline"},
		{"mcp"}, {"mcp-probe"}, {"codex-pane"}, {"copilot-pane"},
		{"service"}, {"service", "install"}, {"service", "uninstall"}, {"service", "status"},
		// With another argument, --version starts the server.
		{"--version", "extra"},
		// Both start the server: --listen takes --help as its address, and flags end at "".
		{"--listen", "--help"}, {"", "--help"},
		// Help after -- belongs to the command being run.
		{"lock", "r", "--", "cmd", "--help"},
	} {
		err := Check("darwin", args, true)
		if err == nil {
			t.Errorf("admiral %q ran elevated", args)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "Admiral runs as you, not as administrator: open a normal terminal") || !strings.Contains(msg, "admiral service start") {
			t.Errorf("admiral %q refused with %q, want the message that names a normal terminal and admiral service start", args, err)
		}
	}
}

func TestOnWindowsARefusedServiceVerbIsNotToldToStartTheService(t *testing.T) {
	const same = "Admiral runs as you, not as administrator: run the same command in a normal terminal"
	for _, verb := range []string{"install", "uninstall", "status"} {
		args := []string{"service", verb}
		if err := Check("windows", args, true); err == nil || err.Error() != same {
			t.Errorf("admiral %q on Windows = %v, want %q", args, err, same)
		}
		if err := Check("darwin", args, true); err == nil || !strings.Contains(err.Error(), "admiral service start") {
			t.Errorf("admiral %q on a Mac = %v, want the message unchanged", args, err)
		}
	}
	if err := Check("windows", []string{"ships"}, true); err == nil || !strings.Contains(err.Error(), "admiral service start") {
		t.Errorf("admiral ships on Windows = %v, want it to name admiral service start", err)
	}
}

func TestAnElevatedRunMayUseTheExemptCommands(t *testing.T) {
	for _, args := range [][]string{
		{"service", "start"}, {"service", "stop"}, {"service", "restart"},
		{"--version"}, {"help"}, {"--help"}, {"-h"},
		{"ships", "--help"}, {"fleet", "-h"}, {"service", "--help"}, {"service", "start", "--help"},
	} {
		if err := Check("windows", args, true); err != nil {
			t.Errorf("admiral %q elevated = %v, want it to run", args, err)
		}
	}
}

func TestARunThatIsNotElevatedIsNeverRefused(t *testing.T) {
	for _, args := range [][]string{
		{}, {"ships"}, {"guard", "pretooluse"}, {"service", "install"}, {"service", "start"},
	} {
		if err := Check("windows", args, false); err != nil {
			t.Errorf("admiral %q = %v, want it to run", args, err)
		}
	}
}
