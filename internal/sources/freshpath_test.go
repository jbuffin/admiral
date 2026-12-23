package sources

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAPluginsBareCommandIsLookedUpOnTheBaseEnvironmentsPath(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "plugins", "probe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{"name": "probe", "description": "exits", "command": "fake-plugin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work"}}}
	r := &runner{key: "probe", home: home, cfg: func() *config.Config { return cfg }}
	fresh, _ := childenvtest.SplitPath(t)
	// On Windows a shim, as npx is: a plugin's command may be one.
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(fresh, "fake-plugin.cmd"), []byte("@exit 0\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		testexe.Write(t, filepath.Join(fresh, "fake-plugin"), "#!/bin/sh\nexit 0\n")
	}

	c, err := r.open(1, config.Source{Key: "probe", Plugin: "probe", Fleet: "work"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-c.exited()
}
