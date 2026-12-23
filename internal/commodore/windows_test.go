// A Windows station refuses a Commodore older than its own minimum, where a Mac or Linux one only warns.
package commodore_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/skillindex"
)

func TestOnlyWindowsRefusesACommodoreBelowItsOwnMinimum(t *testing.T) {
	const reason = "This Commodore doesn't run on Windows yet"
	for _, c := range []struct {
		goos, version, state, minimum, refusal string
	}{
		{"windows", "3.5.0", "outdated", "3.10.0", reason},
		{"windows", "3.9.9", "outdated", "3.10.0", reason},
		{"windows", "3.10.0", "ok", "", ""},
		{"windows", "4.0.0", "ok", "", ""},
		{"darwin", "3.4.0", "outdated", "3.5.0", ""},
		{"darwin", "3.5.0", "ok", "", ""},
		{"linux", "3.4.0", "outdated", "3.5.0", ""},
		{"linux", "3.9.9", "ok", "", ""},
		{"windows", "", "unknown-version", "", reason},
		{"windows", "latest", "unknown-version", "", reason},
		{"windows", "v3.5.0", "unknown-version", "", reason},
		{"windows", "3.10.0-beta.1", "ok", "", ""},
		{"windows", "3.9.9-beta.1", "outdated", "3.10.0", reason},
		{"windows", "3.9-beta", "outdated", "3.10.0", reason},
		{"darwin", "latest", "ok", "", ""},
		{"linux", "v3.5.0", "ok", "", ""},
	} {
		found := skillindex.Commodore{Name: "j:commodore", Plugin: "j@m", Version: c.version}
		s := commodore.StateOf(found, true, "", c.goos)
		if s.State != c.state || s.Minimum != c.minimum {
			t.Errorf("%s %s: state %q minimum %q, want %q %q", c.goos, c.version, s.State, s.Minimum, c.state, c.minimum)
		}
		if got := commodore.Refusal(found, true, c.goos); got != c.refusal {
			t.Errorf("%s %s: Refusal = %q, want %q", c.goos, c.version, got, c.refusal)
		}
	}
}
