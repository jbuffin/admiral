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

func TestAPlaintextCopilotLoginIsSeenOnLinuxOnly(t *testing.T) {
	signedIn := "// User settings belong in settings.json.\n" + `{"loggedInUsers":[{"host":"https://github.com","login":"octo"}],"lastLoggedInUser":{"login":"octo"}}`
	for _, c := range []struct {
		name, goos, config string
		want               bool
	}{
		{"signed in on linux", "linux", signedIn, true},
		{"signed in on a Mac, where the login is in the Keychain", "darwin", signedIn, false},
		{"no users", "linux", `{"loggedInUsers":[]}`, false},
		{"no config", "linux", "", false},
		{"not JSON", "linux", "{nope", false},
	} {
		if got := CopilotPlaintextLogin(c.goos, copilotHomeWith(t, c.config)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTheLoginHintNamesTheFileAndCopiesNothing(t *testing.T) {
	home := copilotHomeWith(t, `{"loggedInUsers":[{"login":"octo"}]}`)
	hint := CopilotLoginHint("linux", home)
	if !strings.Contains(hint, "config.json") || !strings.Contains(hint, "keyring") {
		t.Errorf("hint = %q, want it to name config.json and the keyring", hint)
	}
	if strings.Contains(hint, "octo") {
		t.Errorf("hint = %q carries the login", hint)
	}
	if CopilotLoginHint("darwin", home) != "" {
		t.Error("a Mac got a hint")
	}
}
