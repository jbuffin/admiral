package ships

import (
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Anchored here means anchored and staying; the glossary's Anchored also covers
// the exit-0 ship that is leaving.
const (
	StatusUnderway = "underway"
	StatusNeedsYou = "needs_you"
	// StatusStandingBy is a wire-only status: the ship's turn ended with nothing to answer.
	StatusStandingBy = "standing_by"
	StatusAnchored   = "anchored"
	StatusSailingOff = "sailing_off"
	StatusLost       = "lost"
)

var (
	// NoHookWait is how long a launched ship may go without any hook before it
	// counts as needing you.
	NoHookWait   = delay.From("ADMIRAL_NO_HOOK_WAIT", 10*time.Second)
	SailOffDelay = delay.From("ADMIRAL_SAIL_OFF_DELAY", 3*time.Second)
)

func exitedCleanly(s sessionhost.Session) bool {
	return s.PaneDead && s.Signal == "" && s.ExitStatus == 0
}

// status: pane death beats everything; otherwise the hooks' @admiral-state decides.
func status(s sessionhost.Session, now time.Time) string {
	switch {
	case exitedCleanly(s):
		return StatusSailingOff
	case s.PaneDead:
		return StatusAnchored
	case s.State == "needs_you":
		return StatusNeedsYou
	case s.State != "":
		return StatusUnderway
	}
	if t, err := time.Parse(time.RFC3339, s.Options["launched"]); err == nil && now.Sub(t) >= NoHookWait {
		return StatusNeedsYou
	}
	return StatusUnderway
}

func exit(s sessionhost.Session) (code *int, sig *string) {
	if !s.PaneDead || exitedCleanly(s) {
		return nil, nil
	}
	if s.Signal != "" {
		n := strings.TrimPrefix(strings.ToUpper(s.Signal), "SIG")
		return nil, &n
	}
	c := s.ExitStatus
	return &c, nil
}

type OrderKey struct{ Source, OrderID string }

// HiddenOrders is the orders that have a ship of any status; a launch from one is refused unless the engineer sends anyway.
func HiddenOrders(list []Ship) map[OrderKey]bool {
	out := map[OrderKey]bool{}
	for _, sh := range list {
		if sh.Source != "" && sh.OrderID != "" && sh.OrderStation == "" {
			out[OrderKey{sh.Source, sh.OrderID}] = true
		}
	}
	return out
}

// IsLive is a ship that is working or waiting, whatever it waits on.
func IsLive(status string) bool {
	return status == StatusUnderway || status == StatusNeedsYou || status == StatusStandingBy
}

// StandsBy is a plain stop: the turn ended, no report escalates it and no crew boat waits on the engineer.
func StandsBy(status, reason, result string, crew []CrewBoat) bool {
	return status == StatusNeedsYou && reason == "stop" && result != "partial" && result != "failed" &&
		!slices.ContainsFunc(crew, func(b CrewBoat) bool { return b.Status == sessionhost.CrewNeedsYou })
}
