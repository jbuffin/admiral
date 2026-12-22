package launcher

import "testing"

func TestAProtectedFolderWithNoDriveIsProtectedOnEveryDrive(t *testing.T) {
	ctx := ArgsContext{Home: `C:\Users\me`, AdmiralHome: `C:\Users\me\.admiral`,
		DockEnv: map[string]string{"CODEX_HOME": `\Users\me\codex-work`}, FleetDirs: []string{"/Users/me/codex-other"}}
	for dir, want := range map[string]bool{
		`C:\Users\me\codex-work`:       false,
		`C:\Users\me\codex-work\rules`: false,
		`C:\Users\me\codex-other`:      false,
		`C:\Users\me\notes`:            true,
		`C:\`:                          false,
		`\`:                            false,
	} {
		if got := ctx.mayAdd("codex", dir); got != want {
			t.Errorf("mayAdd(%s) = %v, want %v", dir, got, want)
		}
	}
}
