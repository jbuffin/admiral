// A folder another fleet reads under another spelling is still shared.
package commodore_test

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/commodore"
)

func TestSwitchLeavesAFolderAnotherFleetReadsThroughTheDataVolume(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Data volume is a Mac's second spelling")
	}
	r := newRig(t, "codex")
	dir := looseSkill(t, r.agentsSkills(), "commodore")
	real, err := filepath.EvalSymlinks(r.home)
	if err != nil {
		t.Fatal(err)
	}
	other := r.dock()
	other.Env = map[string]string{"HOME": filepath.Join("/System/Volumes/Data", real), "CODEX_HOME": filepath.Join(t.TempDir(), "other-identity")}
	s := r.switcher()
	s.Others = []commodore.OtherDock{{FleetName: "Twin", Dock: other}}

	res := s.Run(context.Background())

	if res.Code != "shared-copy" {
		t.Fatalf("code = %q, want shared-copy (%+v)", res.Code, res)
	}
	assertSkillAt(t, dir, "commodore")
}
