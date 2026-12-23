package crew_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/crew"
)

func TestReservedNameIsEveryWindowsDeviceNameInAnyCaseWithOrWithoutAnExtension(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"con", "nul", "aux", "prn",
		"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
		"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9",
		"NUL", "Con", "CoM1", "nul.md", "AUX.txt", "lpt9.tar.gz",
	} {
		if !crew.ReservedName(name) {
			t.Errorf("ReservedName(%q) = false, want true", name)
		}
	}
}

func TestReservedNameLeavesNamesThatOnlyResembleADeviceName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "null", "console", "com", "com0", "com10", "lpt0", "nul-ii", "my-nul", "connie", "auxiliary", "md.nul"} {
		if crew.ReservedName(name) {
			t.Errorf("ReservedName(%q) = true, want false", name)
		}
	}
}
