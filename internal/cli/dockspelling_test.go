package cli

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
)

func TestSetupReadsADocksVariableWhateverItsSpellingOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			got := dockEnv(config.Harness{Env: map[string]string{"claude_config_dir": "/dock"}}, "CLAUDE_CONFIG_DIR")
			if (got == "/dock") != (goos == "windows") {
				t.Errorf("dockEnv = %q", got)
			}
		})
	}
}
