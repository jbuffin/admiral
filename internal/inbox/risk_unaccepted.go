package inbox

import (
	"errors"
	"time"
)

// KindRiskUnaccepted is a stub of the red phase.
const KindRiskUnaccepted = "risk_unaccepted"

// RiskUnaccepted is a stub of the red phase.
type RiskUnaccepted struct {
	Fleet    string    `json:"fleet"`
	Harness  string    `json:"harness"`
	Platform string    `json:"platform"`
	What     string    `json:"what"`
	Proposal string    `json:"proposal,omitempty"`
	At       time.Time `json:"at"`
}

// PublishRiskUnaccepted is a stub of the red phase.
func PublishRiskUnaccepted(home string, r RiskUnaccepted, message string) (string, error) {
	return "", errors.New("not implemented")
}

// CloseRiskUnaccepted is a stub of the red phase.
func CloseRiskUnaccepted(home, fleet, harness, platform string) error { return nil }
