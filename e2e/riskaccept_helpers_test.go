package e2e

import (
	"encoding/json"
	"os"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/riskaccept"
)

// acceptRisks records the risk acceptance of every fleet in the home's config for Codex and Copilot on this platform, so a journey that is not about the gate launches those ships.
// A journey that is about the gate starts its home without it.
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
