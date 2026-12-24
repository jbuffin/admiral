// Windows spells the search path "Path", so the install and update commands must not end up with two of them.
package commodore

import (
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestTheShipPathKeepsOneSearchPathOnWindows(t *testing.T) {
	for _, c := range []struct {
		goos    string
		entries int
	}{{"windows", 1}, {"darwin", 2}} {
		t.Run(c.goos, func(t *testing.T) {
			t.Cleanup(computer.SetGOOS(c.goos))
			var paths []string
			for _, kv := range withShipPath([]string{"Path=base-dir", "OTHER=1"}, "ship-bin") {
				if name, _, _ := strings.Cut(kv, "="); strings.EqualFold(name, "PATH") {
					paths = append(paths, kv)
				}
			}
			if len(paths) != c.entries {
				t.Fatalf("search paths = %q, want %d", paths, c.entries)
			}
			joined := strings.Join(paths, " ")
			if !strings.Contains(joined, "ship-bin") || !strings.Contains(joined, "base-dir") {
				t.Errorf("search paths = %q, want both the ship's bin and the existing path", paths)
			}
			if c.goos == "darwin" && !slices.Contains(paths, "Path=base-dir") {
				t.Errorf("search paths = %q, want a Mac to leave its own Path variable alone", paths)
			}
		})
	}
}
