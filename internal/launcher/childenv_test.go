package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

func environ(env map[string]string) []string {
	var out []string
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func TestAShipStartsFromTheBaseEnvironment(t *testing.T) {
	childenvtest.Fresh(t)
	env := environ((&Launcher{Home: t.TempDir(), Tmux: "tmux"}).shipEnv(config.Harness{Env: map[string]string{"A": "1"}}))
	childenvtest.Check(t, "a ship", env)
	if !slices.Contains(env, "A=1") {
		t.Error("the dock's own variable is gone")
	}
}

func TestARestrictedShipLosesItsCredentialsWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, func(base []string) []string {
		env := map[string]string{}
		for _, kv := range base {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		ScrubRestrictedEnv(env)
		return environ(env)
	}, "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GIT_CONFIG_PARAMETERS", "GIT_ASKPASS", "SSH_ASKPASS",
		"SSH_AUTH_SOCK", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", GitGuardLogEnv)
}

func TestSafeGitDropsGitsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	read := fakeGit(t)
	childenvtest.Scrubs(t, func(env []string) []string {
		return read(t, env, func(dir string) { _, _ = safeGit(dir, "status") })
	}, "GIT_DIR", "GIT_EXEC_PATH")
}

func TestSafeGitStartsFromTheBaseEnvironment(t *testing.T) {
	read := fakeGit(t)
	childenvtest.Fresh(t)
	childenvtest.Check(t, "git", read(t, nil, func(dir string) { _, _ = safeGit(dir, "status") }))
}

// fakeGit puts a git on PATH that records its environment; read runs start with env set and returns the record.
func fakeGit(t *testing.T) func(t *testing.T, env []string, start func(dir string)) []string {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	bin := t.TempDir()
	out := filepath.Join(bin, "env")
	testexe.Write(t, filepath.Join(bin, "git"), "#!/bin/sh\n/usr/bin/env >'"+out+"'\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(t *testing.T, env []string, start func(string)) []string {
		t.Helper()
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			t.Setenv(k, v)
		}
		start(bin)
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("git never ran: %v", err)
		}
		return strings.Split(string(data), "\n")
	}
}

func TestAShipLosesTheTmuxVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, func(base []string) []string {
		defer childenv.Use(func() []string { return slices.Clone(base) })()
		return environ((&Launcher{Home: t.TempDir(), Tmux: "tmux"}).shipEnv(config.Harness{}))
	}, "TMUX", "TMUX_PANE")
}

func TestGitKeepsThePromptAndSSHSettingsItsEnvironmentAlreadyHas(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			t.Cleanup(childenv.Use(func() []string { return []string{"git_terminal_prompt=1", "Git_Ssh_Command=own"} }))
			var got []string
			read := func(cmd *exec.Cmd) ([]byte, error) { got = cmd.Env; return nil, nil }
			if _, err := runGit(0, read, t.TempDir(), "status"); err != nil {
				t.Fatal(err)
			}
			for _, added := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes"} {
				if slices.Contains(got, added) != (goos != "windows") {
					t.Errorf("env = %q on %s", got, goos)
				}
			}
		})
	}
}
