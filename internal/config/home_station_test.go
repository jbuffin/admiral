// The home_station key: parsed, served in the view, written and cleared.
package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

var (
	homeA = strings.Repeat("a", 32)
	homeB = strings.Repeat("b", 32)
)

func TestHomeStationInTheFileIsServedAndReloaded(t *testing.T) {
	m, dir := openView(t, `{"version":1,`+alphaBravo+`}`)
	wantServed := func(when, want string) {
		t.Helper()
		v := m.View()
		if v.Error != nil {
			t.Fatalf("%s, config refused: %s", when, v.Error.Message)
		}
		if v.HomeStation != want {
			t.Errorf("%s, view home_station = %q, want %q", when, v.HomeStation, want)
		}
	}
	wantServed("with no key", "")
	writeFile(t, dir, `{"version":1,"home_station":"`+homeA+`",`+alphaBravo+`}`)
	m.Reload()
	wantServed("with the key", homeA)
}

func TestHomeStationEmptyInTheFileIsUnset(t *testing.T) {
	cfg, err := config.Parse([]byte(`{"version":1,"home_station":"",` + alphaBravo + `}`))
	if err != nil || cfg.HomeStation != "" {
		t.Errorf("Parse with an empty home_station = %v, want it unset", err)
	}
}

func TestHomeStationThatIsNoStationIDIsAParseError(t *testing.T) {
	for _, v := range []string{`5`, `"not-a-station"`} {
		_, err := config.Parse([]byte(`{"version":1,"home_station":` + v + `,` + alphaBravo + `}`))
		if err == nil || !strings.HasPrefix(err.Error(), "home_station:") {
			t.Errorf("Parse with home_station %s = %v, want an error starting \"home_station:\"", v, err)
		}
	}
}

func TestHomeStationSetAndClearedKeepsEveryOtherKey(t *testing.T) {
	m, dir := openView(t, strings.Replace(richConfig, `"favorite_skills"`, `"default_fleet": "nope", "favorite_skills"`, 1))
	path := filepath.Join(dir, "config.json")
	before := decode(t, path)
	delete(before, "favorite_skills") // retired: a write drops it
	if _, ok := before["default_fleet"]; !ok {
		t.Fatal("the fixture lost its default_fleet key")
	}
	wantOthersKept := func(when string, extra int) {
		t.Helper()
		after := decode(t, path)
		for k, want := range before {
			if !jsonEqual(t, want, after[k]) {
				t.Errorf("%s, %q changed: before %s, after %s", when, k, want, after[k])
			}
		}
		if len(after) != len(before)+extra {
			t.Errorf("%s, top-level keys = %d, want %d", when, len(after), len(before)+extra)
		}
	}

	if err := m.SetHomeStation(homeB); err != nil {
		t.Fatalf("SetHomeStation: %v", err)
	}
	if got := string(decode(t, path)["home_station"]); got != `"`+homeB+`"` {
		t.Errorf("home_station in the file = %s, want %q", got, homeB)
	}
	wantOthersKept("after the set", 1)
	if got := m.View().HomeStation; got != homeB {
		t.Errorf("view home_station after the set = %q, want %q", got, homeB)
	}

	if err := m.SetHomeStation(""); err != nil {
		t.Fatalf("clear the home station: %v", err)
	}
	if got, ok := decode(t, path)["home_station"]; ok {
		t.Errorf("home_station after the clear = %s, want the key gone", got)
	}
	wantOthersKept("after the clear", 0)
	if got := m.View().HomeStation; got != "" {
		t.Errorf("view home_station after the clear = %q, want \"\"", got)
	}
}

func TestHomeStationWriteToAnInvalidFileIsAConflict(t *testing.T) {
	m, dir := openView(t, `{"version":1,`+alphaBravo+`}`)
	const broken = `{"version":1,`
	writeFile(t, dir, broken)
	if err := m.SetHomeStation(homeA); !errors.Is(err, config.ErrConflict) {
		t.Errorf("SetHomeStation on a broken file = %v, want ErrConflict", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "config.json")); err != nil || string(got) != broken {
		t.Errorf("the refused write left %q (%v), want the file as it was", got, err)
	}
}
