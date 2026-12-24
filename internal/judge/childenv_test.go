package judge

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestTheJudgeLosesAShipsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, scrub, "CLAUDECODE", "ADMIRAL_SHIP")
}
