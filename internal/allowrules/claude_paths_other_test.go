//go:build !windows

package allowrules

// Off Windows, /c is a real folder, so a path below it is judged as it is spelled.

import "testing"

func TestAPathBelowSlashCIsNotADriveOffWindows(t *testing.T) {
	const adm = "/c/Users/me/adm"
	own := claude("alpha", "1", "Edit", "/"+adm+"/reports/alpha.json")
	if got, refused := Candidates([]Prompt{own}, nil, adm); len(got) != 1 {
		t.Errorf("own report: candidates %v, refusals %+v, want it proposed", got, refused)
	}
	other := claude("alpha", "2", "Bash", "mytool "+adm+"/reports/beta.json")
	if got, _ := Candidates([]Prompt{other}, nil, adm); len(got) != 0 {
		t.Errorf("another ship's report: proposed %+v", got[0].Rule)
	}
}
