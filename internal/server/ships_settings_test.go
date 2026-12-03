// The station's ship limits over HTTP.
package server_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func shipsSettings(t *testing.T, f *fleetFixture, target string) map[string]int {
	t.Helper()
	code, body := f.do(http.MethodGet, target, nil)
	var got map[string]int
	if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil {
		t.Fatalf("GET %s = %d %s, want 200 with the two limits", target, code, body)
	}
	return got
}

func TestShipsSettingsReadAndSaveBothLimits(t *testing.T) {
	for _, prefix := range []string{"/api", "/api/v1"} {
		f := newFleetFixture(t, fleetsFixture)
		path := prefix + "/ships-settings"
		if got := shipsSettings(t, f, path); got["max_ships"] != 3 || got["campaign_max_ships"] != 3 {
			t.Errorf("defaults = %v, want 3 and 3", got)
		}
		if code, body := f.do(http.MethodPut, path, `{"max_ships":150,"campaign_max_ships":7}`); code != http.StatusOK {
			t.Fatalf("PUT %s = %d %s, want 200", path, code, body)
		}
		if got := shipsSettings(t, f, path); got["max_ships"] != 150 || got["campaign_max_ships"] != 7 {
			t.Errorf("after save = %v, want 150 and 7", got)
		}
		var file map[string]any
		if err := json.Unmarshal([]byte(f.file()), &file); err != nil || file["max_ships"] != 150.0 || file["campaign_max_ships"] != 7.0 {
			t.Errorf("config.json err %v:\n%s", err, f.file())
		}
	}
}

func TestShipsSettingsRefusesABadValueAndLeavesTheFile(t *testing.T) {
	f := newFleetFixture(t, fleetsFixture)
	before := f.file()
	for _, bad := range []string{
		`{"max_ships":0,"campaign_max_ships":3}`,
		`{"max_ships":3,"campaign_max_ships":0}`,
		`{"max_ships":3,"campaign_max_ships":101}`,
		`not json`,
	} {
		code, body := f.do(http.MethodPut, "/api/ships-settings", bad)
		if code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("PUT %s = %d %s, want 400 or 422", bad, code, body)
		}
	}
	if f.file() != before {
		t.Errorf("a refused save changed config.json:\n%s", f.file())
	}
}

func TestPutShipsSettingsOnABrokenConfigIsAConflict(t *testing.T) {
	f := newFleetFixture(t, fleetsFixture)
	if err := os.WriteFile(filepath.Join(f.home, config.FileName), []byte(`{"fleets": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, body := f.do(http.MethodPut, "/api/ships-settings", `{"max_ships":3,"campaign_max_ships":3}`); code != http.StatusConflict {
		t.Errorf("code %d, want 409; body %s", code, body)
	}
}
