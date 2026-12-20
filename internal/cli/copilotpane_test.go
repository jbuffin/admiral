package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type paneExec struct {
	path string
	argv []string
	env  []string
}

func stubPaneExec(t *testing.T) *paneExec {
	t.Helper()
	got := &paneExec{}
	prev := execCopilot
	execCopilot = func(path string, argv, env []string) error {
		got.path, got.argv, got.env = path, argv, env
		return nil
	}
	t.Cleanup(func() { execCopilot = prev })
	return got
}

func copilotPaneHome(t *testing.T, config string) string {
	t.Helper()
	home := t.TempDir()
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

const paneConfig = `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},"authTokens":{"https://github.com:octo:github":{"token":"fake-token-suffixed"},"https://github.com:octo":{"token":"fake-token-work-2"}}}`

func TestCopilotPaneRunsCopilotWithTheEngineersTokenInItsEnvironmentOnly(t *testing.T) {
	got := stubPaneExec(t)
	t.Setenv("COPILOT_HOME", "/chat/home")
	t.Setenv("GH_TOKEN", "")
	home := copilotPaneHome(t, paneConfig)
	if err := CopilotPane([]string{"--home", home, "--", "/bin/copilot", "--model", "m"}, IO{}); err != nil {
		t.Fatal(err)
	}
	if got.path != "/bin/copilot" || !slices.Equal(got.argv, []string{"/bin/copilot", "--model", "m"}) {
		t.Errorf("ran %q %q, want /bin/copilot with its own args", got.path, got.argv)
	}
	if !slices.Contains(got.env, "COPILOT_GITHUB_TOKEN=fake-token-work-2") || !slices.Contains(got.env, "COPILOT_HOME=/chat/home") {
		t.Errorf("env lacks the token or the chat's home: %d entries", len(got.env))
	}
	if strings.Contains(strings.Join(got.argv, " "), "fake-token-work-2") {
		t.Error("the token is on the command line")
	}
}

func TestCopilotPaneRunsCopilotWithoutATokenWhenConfigHasNone(t *testing.T) {
	for name, c := range map[string]struct{ config, ghToken string }{
		"no token in config": {`{"loggedInUsers":[{"login":"octo"}]}`, ""},
		"no config":          {"", ""},
	} {
		got := stubPaneExec(t)
		t.Setenv("GH_TOKEN", c.ghToken)
		if err := CopilotPane([]string{"--home", copilotPaneHome(t, c.config), "--", "/bin/copilot"}, IO{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.path != "/bin/copilot" {
			t.Errorf("%s: ran %q, want copilot started anyway", name, got.path)
		}
		for _, kv := range got.env {
			if strings.HasPrefix(kv, "COPILOT_GITHUB_TOKEN=") {
				t.Errorf("%s: env sets COPILOT_GITHUB_TOKEN", name)
			}
		}
	}
}

func TestCopilotPaneRefusesAMissingHomeOrCommand(t *testing.T) {
	stubPaneExec(t)
	for _, args := range [][]string{{}, {"--home", "/x"}, {"--home", "/x", "--"}, {"--", "/bin/copilot"}, {"--wat"}} {
		if err := CopilotPane(args, IO{}); err == nil {
			t.Errorf("args %q: no error", args)
		}
	}
}

func TestCopilotPaneRefusesAnUnknownFlagBeforeTheCommand(t *testing.T) {
	got := stubPaneExec(t)
	err := CopilotPane([]string{"--home", "/x", "--wat", "--", "/bin/copilot"}, IO{})
	if err == nil || !strings.Contains(err.Error(), "usage: admiral copilot-pane") {
		t.Errorf("error = %v, want the usage error", err)
	}
	if got.path != "" {
		t.Error("an unknown flag still ran Copilot")
	}
}
