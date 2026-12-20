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

func TestTheLoginTokenIsTheLastLoggedInUsersFromConfig(t *testing.T) {
	for _, c := range []struct {
		name, config, want string
	}{
		{"the last logged-in user", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},
			"loggedInUsers":[{"host":"https://github.com","login":"other"},{"host":"https://github.com","login":"octo"}],
			"authTokens":{"https://github.com:other":{"token":"fake-token-other"},"https://github.com:octo":{"token":"fake-token-work-2"}}}`, "fake-token-work-2"},
		{"comment lines before the JSON", "// User settings belong in settings.json.\n// This file is managed automatically.\n" + `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},
			"authTokens":{"https://github.com:octo":{"token":"fake-token-work-2"}}}`, "fake-token-work-2"},
		{"the only logged-in user when none was last", `{"loggedInUsers":[{"host":"https://github.com","login":"octo"}],
			"authTokens":{"https://github.com:octo":{"token":"fake-token-work-2"}}}`, "fake-token-work-2"},
		{"an older bare string token", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},"authTokens":{"https://github.com:octo":"fake-token-work-2"}}`, "fake-token-work-2"},
		{"the plain key, not the :github one", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},
			"authTokens":{"https://github.com:octo:github":{"token":"fake-token-suffixed"},"https://github.com:octo":{"token":"fake-token-work-2"}}}`, "fake-token-work-2"},
		{"only a :github key", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},
			"authTokens":{"https://github.com:octo:github":{"token":"fake-token-suffixed"}}}`, ""},
		{"two users and none last", `{"loggedInUsers":[{"host":"h","login":"a"},{"host":"h","login":"b"}],"authTokens":{"h:a":{"token":"fake-token-a"},"h:b":{"token":"fake-token-b"}}}`, ""},
		{"last user has no token", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},"authTokens":{"https://github.com:other":{"token":"fake-token-other"}}}`, ""},
		{"no authTokens, as on a Mac", `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},"loggedInUsers":[{"host":"https://github.com","login":"octo"}]}`, ""},
		{"a token that is not a string", `{"lastLoggedInUser":{"host":"h","login":"octo"},"authTokens":{"h:octo":{"nested":"fake-token-work-2"}}}`, ""},
		{"not JSON", "{nope", ""},
		{"no config", "", ""},
	} {
		if got := CopilotLoginToken(copilotHomeWith(t, c.config)); got != c.want {
			t.Errorf("%s: token = %q, want %q", c.name, got, c.want)
		}
	}
	if got := CopilotLoginToken(""); got != "" {
		t.Errorf("no home: token = %q, want none", got)
	}
}

func TestTheLoginHintComesOnlyOnLinuxForASignOutWithAUserInConfig(t *testing.T) {
	signedIn := "// User settings belong in settings.json.\n// This file is managed automatically.\n" + `{"loggedInUsers":[{"host":"https://github.com","login":"octo"}]}`
	withToken := `{"lastLoggedInUser":{"host":"https://github.com","login":"octo"},"loggedInUsers":[{"host":"https://github.com","login":"octo"}],"authTokens":{"https://github.com:octo":{"token":"fake-token-work-2"}}}`
	for _, c := range []struct {
		name, goos, config, failure string
		want                        bool
	}{
		{"signed out on linux", "linux", signedIn, "Error: not logged in, run copilot login", true},
		{"signed out with a token the run did get", "linux", withToken, "Error: not logged in, run copilot login", true},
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
		if strings.Contains(got, "octo") || strings.Contains(got, "fake-token") {
			t.Errorf("%s: the hint carries the login or token: %q", c.name, got)
		}
		if strings.Contains(got, "keyring running") {
			t.Errorf("%s: the hint still tells the engineer to run a keyring: %q", c.name, got)
		}
	}
}
