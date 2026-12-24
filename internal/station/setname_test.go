// Writing this station's name to station.json.
package station_test

import (
	"os"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/station"
)

func TestSetNameKeepsTheIDAndReplacesTheFile(t *testing.T) {
	for name, body := range map[string]string{
		"a file with no name":      `{"id":"` + storedID + `"}`,
		"a file with an older one": `{"id":"` + storedID + `","name":"Old"}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			path := seed(t, home, body)
			if err := station.SetName(home, "Studio"); err != nil {
				t.Fatalf("SetName: %v", err)
			}
			if got := load(t, home, macStudio()); got.ID != storedID || got.Name != "Studio" {
				t.Errorf("Load after SetName = %+v, want ID %s named Studio", got, storedID)
			}
			info, err := os.Stat(path)
			if err != nil || (testexe.ModeBits() && info.Mode().Perm() != 0o600) {
				t.Errorf("station.json: %v %v, want mode 600", info, err)
			}
		})
	}
}

func TestSetNameRefusesAndKeepsAFileItCannotTrust(t *testing.T) {
	for name, body := range map[string]string{
		"damaged": `{"id":`,
		"bad ID":  `{"id":"nope","name":"Old"}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			path := seed(t, home, body)
			if err := station.SetName(home, "Studio"); err == nil {
				t.Error("SetName succeeded, want an error")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != body {
				t.Errorf("station.json = %q %v, want it untouched", got, err)
			}
		})
	}
}
