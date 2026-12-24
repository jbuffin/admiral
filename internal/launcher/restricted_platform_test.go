// A Windows station refuses a restricted ship when it is asked for one; the platform is injected.
package launcher_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestOnlyAWindowsStationRefusesARestrictedShipForItsPlatform(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work},
		Harnesses: []config.Harness{{Name: "claude", Executable: testexe.Program(), Found: true}}}}}
	check := func(level standing.Restricted) *launcher.Error {
		_, lerr := launcher.CheckSpec(cfg, home, launcher.Request{Fleet: "work", Harness: "claude", Dir: work,
			Skill: launcher.Skill{Kind: "none"}, Restricted: level})
		return lerr
	}
	for _, goos := range []string{"windows", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(computer.SetGOOS(goos))
			for _, level := range []standing.Restricted{standing.Investigate, standing.DraftFix} {
				lerr := check(level)
				if goos == "windows" && (lerr == nil || !strings.Contains(lerr.Msg, "Windows")) {
					t.Errorf("restricted %s on Windows = %+v, want refused saying why", level, lerr)
				}
				if goos != "windows" && lerr != nil {
					t.Errorf("restricted %s on a Mac = %+v, want accepted", level, lerr)
				}
			}
			if lerr := check(""); lerr != nil {
				t.Errorf("an ordinary ship on %s = %+v, want accepted", goos, lerr)
			}
		})
	}
}
