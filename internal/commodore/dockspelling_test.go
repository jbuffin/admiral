package commodore_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
)

func TestByHandNamesTheDocksFolderWhateverTheVariablesSpellingOnWindows(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			dock := config.Harness{Name: "codex", Env: map[string]string{"codex_home": t.TempDir()}}
			got := commodore.ByHand(dock, commodore.Update)[0]
			if strings.HasPrefix(got, "CODEX_HOME=") != (goos == "windows") {
				t.Errorf("ByHand = %q", got)
			}
		})
	}
}
