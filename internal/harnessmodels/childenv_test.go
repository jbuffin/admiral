package harnessmodels

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestAModelListingLosesAShipsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, scrubbed, "CLAUDECODE", "ADMIRAL_SHIP")
}
