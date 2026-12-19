package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copilotHomeWith(t *testing.T, config string) string {
	t.Helper()
	home := t.TempDir()
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestTheLoginHintComesOnlyOnLinuxForASignOutWithAUserInConfig(t *testing.T) {
	signedIn := "// User settings belong in settings.json.\n" + `{"loggedInUsers":[{"host":"https://github.com","login":"octo"}]}`
	for _, c := range []struct {
		name, goos, config, failure string
		want                        bool
	}{
		{"signed out on linux", "linux", signedIn, "Error: not logged in, run copilot login", true},
		{"a Mac", "darwin", signedIn, "Error: not logged in", false},
		{"a crash, not a sign-out", "linux", signedIn, "panic: runtime error", false},
		{"no users in config", "linux", `{"loggedInUsers":[]}`, "not logged in", false},
		{"no config", "linux", "", "not logged in", false},
		{"config that is not JSON", "linux", "{nope", "not logged in", false},
	} {
		got := CopilotLoginHint(c.goos, copilotHomeWith(t, c.config), c.failure)
		if (got != "") != c.want {
			t.Errorf("%s: hint = %q, want hint %v", c.name, got, c.want)
		}
		if strings.Contains(got, "octo") {
			t.Errorf("%s: the hint carries the login: %q", c.name, got)
		}
	}
}
