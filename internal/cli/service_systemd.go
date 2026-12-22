package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// serviceOS picks the init system; tests set it to run the other platform's half.
var serviceOS = runtimeGOOS()

const systemdUnit = "admiral.service"

const killMode = "# Admiral's tmux servers, and the ships in them, must outlive the service.\nKillMode=process\n"

var (
	serviceLine  = regexp.MustCompile(`(?m)^[ \t]*\[Service\][ \t]*\r?\n`)
	killModeLine = regexp.MustCompile(`(?m)^[ \t]*KillMode[ \t]*=`)
)

func systemdUnitPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "systemd", "user", systemdUnit), nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(user, ".config", "systemd", "user", systemdUnit), nil
}

// systemctl runs systemctl --user from PATH, so tests can put a fake first.
func systemctl(args ...string) (string, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func systemctlMust(args ...string) error {
	if msg, err := systemctl(args...); err != nil {
		return fmt.Errorf("systemctl --user %s: %v: %s", strings.Join(args, " "), err, msg)
	}
	return nil
}

type unitSpec struct {
	Program string
	Log     string
	Path    string
	Home    string // ADMIRAL_HOME as set at install; empty when unset
}

// unitQuote makes s one systemd word: inside quotes, systemd expands % specifiers
// and ExecStart's $ variables, and reads \ and " as escapes.
func unitQuote(s string, execLine bool) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(s)
	if execLine {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	return `"` + s + `"`
}

func writeUnit(path string, s unitSpec) error {
	var env strings.Builder
	if s.Home != "" {
		abs, err := filepath.Abs(s.Home)
		if err != nil {
			return err
		}
		env.WriteString("Environment=" + unitQuote("ADMIRAL_HOME="+abs, false) + "\n")
	}
	env.WriteString("Environment=" + unitQuote("PATH="+s.Path, false) + "\n")
	body := `[Unit]
Description=Admiral
After=network-online.target

[Service]
ExecStart=` + unitQuote(s.Program, true) + `
Restart=on-failure
RestartSec=2
` + killMode + env.String() + `StandardOutput=append:` + s.Log + `
StandardError=append:` + s.Log + `

[Install]
WantedBy=default.target
`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

func systemdInstall(std IO) error {
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}
	prog, err := stableProgramPath()
	if err != nil {
		return err
	}
	unit, err := systemdUnitPath()
	if err != nil {
		return err
	}
	if err := writeUnit(unit, unitSpec{
		Program: prog,
		Log:     filepath.Join(logDir, "admiral.log"),
		Path:    loginShellPath(),
		Home:    os.Getenv("ADMIRAL_HOME"),
	}); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", systemdUnit}, {"restart", systemdUnit}} {
		if err := systemctlMust(args...); err != nil {
			return err
		}
	}
	fmt.Fprintf(std.Out, "Admiral will start at login and restart if it fails. Logs: %s\n", filepath.Join(logDir, "admiral.log"))
	fmt.Fprintln(std.Out, "A user service stops when you log out. On a machine nobody logs in to, keep it running with: sudo loginctl enable-linger $USER")
	return printURL(std)
}

func systemdUninstall(std IO) error {
	unit, err := systemdUnitPath()
	if err != nil {
		return err
	}
	// A unit that was never enabled makes disable fail; that's a clean uninstall.
	_, _ = systemctl("disable", "--now", systemdUnit)
	if err := os.Remove(unit); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = systemctl("daemon-reload")
	fmt.Fprintln(std.Out, "Admiral will no longer start at login.")
	return nil
}

func systemdStatus(std IO) error {
	unit, err := systemdUnitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(unit); err != nil {
		fmt.Fprintln(std.Out, "Service: not installed")
		return nil
	}
	if _, err := systemctl("is-active", "--quiet", systemdUnit); err != nil {
		fmt.Fprintln(std.Out, "Service: installed, not running")
	} else {
		fmt.Fprintln(std.Out, "Service: installed, running")
	}
	return printURL(std)
}

func systemdControl(verb string, std IO) error {
	if verb == "stop" || verb == "restart" {
		if err := repairUnit(); err != nil {
			return err
		}
	}
	if err := systemctlMust(verb, systemdUnit); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Admiral: %s done.\n", verb)
	return nil
}

// repairUnit adds KillMode to a unit written before we set it, without touching the rest, and
// reloads it. A unit that isn't there is left to systemctl to report.
func repairUnit() error {
	path, err := systemdUnitPath()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if killModeLine.Match(old) {
		return nil
	}
	at := serviceLine.FindIndex(old)
	if at == nil {
		return fmt.Errorf("%s has no [Service] section; run admiral service install", path)
	}
	fixed := string(old[:at[1]]) + killMode + string(old[at[1]:])
	if err := os.WriteFile(path, []byte(fixed), 0o644); err != nil {
		return err
	}
	if err := systemctlMust("daemon-reload"); err != nil {
		// Put it back, or the next run would see KillMode and skip the reload systemd still needs.
		return errors.Join(err, os.WriteFile(path, old, 0o644))
	}
	return nil
}
