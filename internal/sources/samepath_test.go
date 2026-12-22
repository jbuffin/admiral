// A plugin's icon stays inside its folder however the link to it is spelled.
package sources_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/sources"
)

func TestAnIconLinkSpelledAnotherWayIsStillInsideThePluginFolder(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the data volume is a Mac's")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "plugins", "demo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"plugin.json": `{"name":"demo","command":"./demo","icon":"icon.svg"}`, "real.svg": "<svg/>"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := "/System/Volumes/Data" + filepath.Join(dir, "real.svg")
	if _, err := os.Stat(other); err != nil {
		t.Skip("no data volume spelling:", err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "icon.svg")); err != nil {
		t.Fatal(err)
	}
	for _, p := range sources.ListPlugins(home) {
		if p.Name == "demo" {
			if !p.Valid || p.IconURL == "" {
				t.Errorf("plugin = %+v, want it valid with its icon", p)
			}
			return
		}
	}
	t.Fatal("plugin demo is not listed")
}
