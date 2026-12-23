// Tests the real token check against what Windows' own whoami reports.
package elevation

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurrentMatchesTheIntegrityLevelWindowsReports(t *testing.T) {
	whoami := filepath.Join(os.Getenv("SystemRoot"), "System32", "whoami.exe")
	out, err := exec.Command(whoami, "/groups").Output()
	if err != nil {
		t.Fatalf("whoami /groups: %v", err)
	}
	groups := string(out)
	// The integrity levels: high and system are elevated, medium is not.
	elevated := strings.Contains(groups, "S-1-16-12288") || strings.Contains(groups, "S-1-16-16384")
	if !elevated && !strings.Contains(groups, "S-1-16-8192") {
		t.Fatalf("whoami /groups names no integrity level:\n%s", groups)
	}
	if got := Current(); got != elevated {
		t.Errorf("Current() = %v, want %v by the integrity level", got, elevated)
	}
}
