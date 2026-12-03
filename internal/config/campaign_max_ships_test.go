// What config.json may say about campaign_max_ships.
package config

import (
	"strings"
	"testing"
)

func TestCampaignMaxShipsParses(t *testing.T) {
	for body, want := range map[string]int{
		`{"version":1}`:                          3,
		`{"version":1,"campaign_max_ships":1}`:   1,
		`{"version":1,"campaign_max_ships":100}`: 100,
	} {
		cfg, err := Parse([]byte(body))
		if err != nil || cfg.CampaignMaxShips != want {
			t.Errorf("Parse(%s): campaign_max_ships %d err %v, want %d", body, cfg.CampaignMaxShips, err, want)
		}
	}
}

func TestCampaignMaxShipsRefusesAValueOutsideOneToAHundred(t *testing.T) {
	for _, bad := range []string{`0`, `101`, `-1`, `3.5`, `"3"`, `null`} {
		_, err := Parse([]byte(`{"version":1,"campaign_max_ships":` + bad + `}`))
		if err == nil || !strings.Contains(err.Error(), "campaign_max_ships") || !strings.Contains(err.Error(), "from 1 to 100") {
			t.Errorf("campaign_max_ships %s: err = %v, want it refused as outside 1 to 100", bad, err)
		}
	}
}

// Passes before the change: the existing key must keep having no ceiling.
func TestMaxShipsAboveAHundredStillLoads(t *testing.T) {
	cfg, err := Parse([]byte(`{"version":1,"max_ships":150}`))
	if err != nil || cfg.MaxShips != 150 {
		t.Errorf("max_ships %d err %v, want 150", cfg.MaxShips, err)
	}
}
