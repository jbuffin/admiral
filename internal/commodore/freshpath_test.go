package commodore_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
)

func TestMarketplaceFollowsTheCacheVariableWhateverItsSpellingOnWindows(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	cache := t.TempDir()
	known := `{"elsewhere":{"source":{"repo":"jbuffin/skills"}}}`
	if err := os.WriteFile(filepath.Join(cache, "known_marketplaces.json"), []byte(known), 0o600); err != nil {
		t.Fatal(err)
	}
	dock := config.Harness{Name: "claude", Env: map[string]string{
		"claude_config_dir": t.TempDir(), "claude_code_plugin_cache_dir": cache}}
	if got := commodore.Marketplace(dock); got != "elsewhere" {
		t.Errorf("Marketplace = %q, want elsewhere", got)
	}
}
