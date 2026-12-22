package sources

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
)

func TestEnvHelper(t *testing.T) { childenvtest.RecordIfAsked(t) }

func TestASourcesPluginStartsFromTheBaseEnvironment(t *testing.T) {
	for _, fleet := range []string{"work", "no-such-fleet"} {
		t.Run(fleet, func(t *testing.T) {
			argv, read := childenvtest.Recorder(t)
			home := t.TempDir()
			manifest, err := json.Marshal(map[string]any{"name": "probe", "description": "records its environment", "command": argv[0], "args": argv[1:]})
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, "plugins", "probe")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{Fleets: []config.Fleet{{Key: "work"}}}
			r := &runner{key: "probe", home: home, cfg: func() *config.Config { return cfg }}
			childenvtest.Fresh(t)

			c, err := r.open(1, config.Source{Key: "probe", Plugin: "probe", Fleet: fleet}, nil)
			if err != nil {
				t.Fatal(err)
			}
			<-c.exited()
			childenvtest.Check(t, "a source", read())
		})
	}
}
