// Tests `admiral help` and what an unknown command or flag prints, by running this binary as admiral.
package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runPlain(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb strings.Builder
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	// A home under a file can't be made, so a run that starts the server fails instead of serving.
	cmd.Env = []string{
		plainMain + "=1",
		"HOME=" + dir, "USERPROFILE=" + dir, "PATH=" + t.TempDir(),
		"ADMIRAL_HOME=" + filepath.Join(file, "admiral"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
	}
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, out.String(), errb.String()
}

func TestHelpListsEveryCommandAndTheServersFlags(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"help", "--help"}, {"--listen", "127.0.0.1:0", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runPlain(t, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d, stderr %q, want exit 0 and nothing on stderr", code, stderr)
			}
			for _, flag := range []string{"--listen", "--version", "--help"} {
				if !strings.Contains(stdout, flag) {
					t.Errorf("help does not name %s:\n%s", flag, stdout)
				}
			}
			for _, c := range commands {
				described := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(c.name) + ` +\S`).MatchString(stdout)
				if described == c.internal {
					t.Errorf("%s (internal %v): listed with a description = %v:\n%s", c.name, c.internal, described, stdout)
				}
			}
		})
	}
}

func TestAnUnknownCommandFailsAndPointsToHelp(t *testing.T) {
	code, stdout, stderr := runPlain(t, "nosuchcommand")
	if code != 2 || stdout != "" || !strings.Contains(stderr, `unknown command "nosuchcommand"`) || !strings.Contains(stderr, "admiral help") {
		t.Errorf("exit %d, stdout %q, stderr %q, want exit 2 naming the command and admiral help on stderr", code, stdout, stderr)
	}
}

func TestAnUnknownServerFlagFailsAndShowsTheFlags(t *testing.T) {
	code, stdout, stderr := runPlain(t, "--nosuchflag")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "not defined: -nosuchflag") || !strings.Contains(stderr, "-listen") {
		t.Errorf("exit %d, stdout %q, stderr %q, want exit 1 naming the flag and -listen on stderr", code, stdout, stderr)
	}
}
