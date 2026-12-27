package launcher_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	admiralhome "github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAWindowsCodexBoatThroughAJunctionToTheProfileIsRefused(t *testing.T) {
	r, ops := profileRig(t)
	junction := filepath.Join(t.TempDir(), "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, r.work).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction: %v: %s", err, out)
	}
	req := r.boat("codex")
	req.Autopilot, req.Dir = false, junction
	refusedFor(t, r.l.LaunchCrew(req), r.work, "")
	if ops.spec.Command != nil {
		t.Errorf("a refused launch started %q", ops.spec.Command)
	}
}

func TestAWindowsCodexBoatGivenTheVerbatimSpellingOfTheProfileIsRefused(t *testing.T) {
	r, ops := profileRig(t)
	verbatim := `\\?\` + r.work
	req := r.boat("codex")
	req.Autopilot, req.Dir, req.Args = false, inCheckout(t, r), []string{"--add-dir", verbatim}
	refusedFor(t, r.l.LaunchCrew(req), verbatim, "--add-dir")
	if ops.spec.Command != nil {
		t.Errorf("a refused launch started %q", ops.spec.Command)
	}
}

// A path from the volume's root and one from a drive's current folder are spellings only Windows has.
func TestAWindowsCodexBoatArgumentWithoutAWholePathIsRefused(t *testing.T) {
	for name, value := range map[string]func(profile string) string{
		"rooted, with no drive": func(p string) string { return strings.TrimPrefix(p, filepath.VolumeName(p)) },
		"relative to a drive":   func(p string) string { return filepath.VolumeName(p) + "src" },
	} {
		t.Run(name, func(t *testing.T) {
			r, ops := profileRig(t)
			req := r.boat("codex")
			req.Autopilot, req.Dir, req.Args = false, inCheckout(t, r), []string{"--add-dir", value(r.work)}
			want := "Codex was not launched: " + value(r.work) + " (from --add-dir) is not a whole path, so Admiral can't tell which folder it is. Remove or change --add-dir in the dock's or the launch's arguments"
			if err := r.l.LaunchCrew(req); err == nil || err.Error() != want || ops.spec.Command != nil {
				t.Errorf("LaunchCrew = %v, started %q; want %q", err, ops.spec.Command, want)
			}
		})
	}
}

// No SetProfile here: %USERPROFILE% points elsewhere and the token's profile is still the one kept out.
func TestWindowsCodexReadsTheProfileFromTheTokenNotTheEnvironment(t *testing.T) {
	real, err := admiralhome.UserProfile()
	if err != nil {
		t.Fatal(err)
	}
	r, ops := newPaneRig(t)
	testexe.SetHome(t, r.work)
	launcher.SetHost(r.l, "windows", func(string) bool { return true })
	req := r.boat("codex")
	req.Autopilot, req.Dir, req.Args = false, inCheckout(t, r), []string{"--add-dir", real}
	refusedFor(t, r.l.LaunchCrew(req), real, "--add-dir")
	if ops.spec.Command != nil {
		t.Errorf("a refused launch started %q", ops.spec.Command)
	}
}
