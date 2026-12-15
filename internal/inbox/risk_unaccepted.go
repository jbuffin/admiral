package inbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/config"
)

// KindRiskUnaccepted lives only in the AdmiralSession directory: an unattended launch or wake that waits for the fleet to accept a harness's risks.
const KindRiskUnaccepted = "risk_unaccepted"

// RiskUnaccepted is the item's risk_unaccepted object.
type RiskUnaccepted struct {
	Fleet    string    `json:"fleet"`
	Harness  string    `json:"harness"`
	Platform string    `json:"platform"`
	What     string    `json:"what"`
	At       time.Time `json:"at"`
	// Held names the launches kept for replay (a few of them), HeldMore counts the rest, and Waiting names the feedback and return wakes that run on their own once accepted.
	Held     []string `json:"held,omitempty"`
	HeldMore int      `json:"held_more,omitempty"`
	Waiting  []string `json:"waiting,omitempty"`
	// NotRetried names the wakes nothing retries: the engineer wakes the ship again once the risks are accepted.
	NotRetried []string `json:"not_retried,omitempty"`
}

// riskItemID is one id per (fleet, harness, platform); the fleet key is hashed so the id stays within 64 characters.
func riskItemID(fleet, harness, platform string) string {
	sum := sha256.Sum256([]byte(fleet))
	return "risk-" + hex.EncodeToString(sum[:4]) + "-" + harness + "-" + platform
}

// PublishRiskUnaccepted writes the item once and leaves an open one as it is; message becomes its body.
func PublishRiskUnaccepted(home string, r RiskUnaccepted, message string) (string, error) {
	if r.Fleet == "" || r.Harness == "" || r.Platform == "" {
		return "", errors.New("inbox: a risk_unaccepted item needs a fleet, a harness and a platform")
	}
	id := riskItemID(r.Fleet, r.Harness, r.Platform)
	err := publishAdmiralItem(home, id, map[string]any{
		"kind":             KindRiskUnaccepted,
		"title":            "Couldn't launch " + r.What + " on " + config.HarnessName(r.Harness),
		"body":             message,
		KindRiskUnaccepted: r,
	})
	return id, err
}

// CloseRiskUnaccepted removes the item for the key and its answer file, so a later lapse opens a fresh one; nothing open is no error.
// A harness that would not make a valid id closes nothing, since the gate sees it before the fleet's docks are checked.
func CloseRiskUnaccepted(home, fleet, harness, platform string) error {
	id := riskItemID(fleet, harness, platform)
	if !idPattern.MatchString(id) {
		return nil
	}
	dir, err := openShipDir(home, AdmiralSession)
	if err != nil {
		return nil
	}
	defer dir.Close()
	var first error
	for _, name := range []string{id + ".json", answerName(id)} {
		if err := dir.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}

// RiskUnaccepted is the object of a risk_unaccepted item.
func (it Item) RiskUnaccepted() (RiskUnaccepted, bool) {
	var r RiskUnaccepted
	return r, json.Unmarshal(it.fields[KindRiskUnaccepted], &r) == nil && r.Fleet != "" && r.Harness != "" && r.Platform != ""
}

// SettleRiskUnaccepted closes the item unless a launch is still held for it; the wakes it names are only notices, so they are let go.
func SettleRiskUnaccepted(home, fleet, harness, platform string) error {
	heldMu.Lock()
	defer heldMu.Unlock()
	path := heldPath(home, fleet, harness, platform)
	hs, err := readHeld(path)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(hs, func(h HeldLaunch) bool { return h.Replayable() }) {
		return nil
	}
	if err := writeHeld(path, nil); err != nil {
		return err
	}
	return CloseRiskUnaccepted(home, fleet, harness, platform)
}
