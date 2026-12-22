package ships

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The repo has a checkout, which the clone path would refuse with a 409, so a 400 came before any clone.
func TestADeviceNameOnWindowsIsRefusedBeforeTheClone(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	checkout := filepath.Join(root, "widget")
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "[remote \"origin\"]\n\turl = https://github.com/acme/widget.git\n"
	if err := os.WriteFile(filepath.Join(checkout, ".git", "config"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, extra string }{
		{"a member", `"skill":{"kind":"none"},"member":"nul"`},
		{"a pin", `"skill":{"kind":"commodore"},"crew":["nul"]`},
	} {
		s := cloneService(t, root, "")
		s.Launcher.GOOS = "windows"
		body := `{"fleet":"work","harness":"claude","clone":true,` + c.extra + `,"text":"see https://github.com/acme/widget/issues/1"}`
		rec := launchPost(t, s, body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "rename this member") {
			t.Errorf("%s: %d %s, want a 400 saying to rename this member", c.name, rec.Code, rec.Body)
		}
	}
}
