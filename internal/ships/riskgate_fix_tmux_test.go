package ships

import "testing"

func TestAFixRefusalOnRiskAcceptanceCarriesTheBody(t *testing.T) {
	t.Parallel()
	a := newAnswerRig(t, 3)
	a.conflicted(t)
	a.s.RiskAccepted = func(string, string) (string, bool, error) { return "darwin", false, nil }
	rec := a.fixRoute("saltpaw")
	wantRefusalBody(t, rec, map[string]string{"error": "Nobody has accepted Claude's risks on this Mac in this fleet", "cause": "risk_unaccepted", "fleet": "work", "harness": "claude", "platform": "darwin"})
	a.nothingStarted(t)
}
