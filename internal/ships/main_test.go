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
	// Linux has no risk lists, so the autopilot gate could accept nothing on a CI runner.
	autopilotgate.SetPlatform("darwin")
	os.Exit(m.Run())
}

// settleHold outlasts every pass that could still act on a ship: the sail-off delay and a few ticks after it.
func settleHold() time.Duration { return SailOffDelay + 4*tick }
