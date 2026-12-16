package e2e

import (
	"encoding/json"
	"os"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/riskaccept"
)

// acceptRisks records every fleet's Codex and Copilot risks as accepted, so a journey not about the gate launches those ships.
func acceptRisks(t *testing.T, home string) {
	t.Helper()
	raw, err := os.ReadFile(configPath(home))
	if err != nil {
		return
	}
	var cfg struct {
		Fleets map[string]json.RawMessage `json:"fleets"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return
	}
	store := &riskaccept.Store{Home: home}
	for fleet := range cfg.Fleets {
		for _, harness := range []string{"codex", "copilot"} {
			var ids []string
			for _, r := range riskaccept.Risks(harness, runtime.GOOS) {
				ids = append(ids, r.ID)
			}
			if len(ids) == 0 {
				continue
			}
			if _, err := store.Accept(fleet, harness, runtime.GOOS, ids, "e2e"); err != nil {
				t.Fatalf("accepting %s's risks in %s: %v", harness, fleet, err)
			}
		}
	}
}

func (w *world) acceptRisk(fleet, harness string) {
	w.t.Helper()
	var ids []string
	for _, r := range riskaccept.Risks(harness, runtime.GOOS) {
		ids = append(ids, r.ID)
	}
	if _, err := (&riskaccept.Store{Home: w.home}).Accept(fleet, harness, runtime.GOOS, ids, "e2e"); err != nil {
		w.t.Fatalf("accepting %s's risks in %s: %v", harness, fleet, err)
	}
}

func (w *world) withdrawRisks(fleet, harness string) {
	w.t.Helper()
	if err := (&riskaccept.Store{Home: w.home}).Withdraw(fleet, harness, runtime.GOOS); err != nil {
		w.t.Fatalf("withdrawing %s's risks in %s: %v", harness, fleet, err)
	}
}
