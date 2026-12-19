package ships

import (
	"os"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/autopilotgate"
)

// The rigs end real ships, so production's tick and sail-off delay would be most of each test's time.
func TestMain(m *testing.M) {
	tick = 25 * time.Millisecond
	SailOffDelay = 200 * time.Millisecond
	// The Linux lists are shorter than the Mac's, so the gate would name different acceptances on a Linux runner.
	autopilotgate.SetPlatform("darwin")
	os.Exit(m.Run())
}

// settleHold outlasts every pass that could still act on a ship: the sail-off delay and a few ticks after it.
func settleHold() time.Duration { return SailOffDelay + 4*tick }
