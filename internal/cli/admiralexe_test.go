package cli

import "testing"

// Git Bash lines name the binary with its extension.
func TestAdmiralExeIsAdmiral(t *testing.T) {
	for _, name := range []string{"admiral", "admiral.exe"} {
		bin := "C:/h/bin/" + name
		if !runsAdmiralStatusline(bin + " statusline") {
			t.Errorf("%s statusline is not taken for Admiral's own line, so the wrapper would run itself", name)
		}
		if got := scoutEnvOverrideRule(bin+" crew launch reviewer --ship other", 0); got != ruleScoutCrewShip {
			t.Errorf("the scout guard says %q for %s crew --ship, want %q", got, name, ruleScoutCrewShip)
		}
	}
}
