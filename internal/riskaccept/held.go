package riskaccept

// The outcomes a held launch's replay answers with.
const (
	OutcomeStarted        = "started"
	OutcomeAlreadyStarted = "already_started"
	OutcomeDropped        = "dropped"
	OutcomeRefused        = "refused"
)

// HeldResult is what became of one held launch when its risks were accepted.
type HeldResult struct {
	Key     string `json:"key"`
	What    string `json:"what"`
	Outcome string `json:"outcome"`
	Ship    string `json:"ship,omitempty"`
	Message string `json:"message,omitempty"`
}
