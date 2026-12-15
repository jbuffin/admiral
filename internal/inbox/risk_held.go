package inbox

import (
	"encoding/json"
	"time"
)

// HeldLaunch is one unattended launch kept for the (fleet, harness, platform) until its risks are accepted.
// A Wake entry only names a wake that retries on its own; it holds no Request.
type HeldLaunch struct {
	Key     string          `json:"key"`
	What    string          `json:"what"`
	At      time.Time       `json:"at"`
	Wake    bool            `json:"wake,omitempty"`
	Request json.RawMessage `json:"request,omitempty"`
}

// HoldLaunch keeps h, replacing the entry with its Key, and opens or refreshes the item so it names every held launch; a Dismissed item opens again.
func HoldLaunch(home string, r RiskUnaccepted, h HeldLaunch, message string) error { return nil }

// HeldLaunches are the launches held for the key, oldest first.
func HeldLaunches(home, fleet, harness, platform string) ([]HeldLaunch, error) { return nil, nil }

// ReleaseHeld removes the named entries and refreshes the item's names.
func ReleaseHeld(home, fleet, harness, platform string, keys ...string) error { return nil }
