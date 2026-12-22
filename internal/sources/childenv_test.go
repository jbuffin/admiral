package sources

import (
	"context"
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

// A source outlives a change to Windows' variables, so it cannot keep the block it was opened with.
func TestTheGitHubSourceReadsItsEnvironmentForEveryGhCall(t *testing.T) {
	first, second := newFakeGH(t), newFakeGH(t)
	first.token("", "fake-token-work-1")
	second.token("", "fake-token-work-2")
	use := first
	g := &githubConn{views: map[string]ghView{}, env: func() []string { return append(os.Environ(), "FAKEGH_DIR="+use.dir) }}
	if _, err := g.initialize(map[string]any{"settings": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	for i, fake := range []*fakeGH{first, second} {
		use = fake
		want := []string{"fake-token-work-1", "fake-token-work-2"}[i]
		if got, err := g.client.Token(context.Background()); err != nil || got != want {
			t.Errorf("Token() = %q, %v, want %q", got, err, want)
		}
	}
}
