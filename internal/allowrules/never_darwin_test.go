package allowrules

// A Mac's disk ignores letter case, so another spelling of Admiral's home is still the home.

import (
	"path/filepath"
	"testing"
)

func TestAnotherLetterCaseOfTheHomeIsStillTheHome(t *testing.T) {
	dir, real, _ := linkedHome(t)
	refusedIn(t, real, readBy(filepath.Join(dir, "ADM", "reports", "beta.json")))
}
