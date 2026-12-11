// Stalled ships: the signs that a ship waiting at an ended turn will not carry on by itself.
package ships

import (
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// The stall signs, as a stall_nudged record names them.
const (
	signNoReport  = "no_report"
	signCrewDone  = "crew_done"
	signOpenShell = "open_task"
)

// StallLine is the chat line saying a stalled ship needs the engineer.
type StallLine struct{ Ship, Name, Text string }

// stallSign is the sign that sess is stalled, "" when it is not.
func stallSign(sess sessionhost.Session, reported bool, firstSeen, now time.Time, wait time.Duration) string {
	return ""
}
