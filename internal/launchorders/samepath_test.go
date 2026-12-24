// A directory remembered or launched under another spelling is still the listed checkout.
package launchorders_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launchorders"
	"github.com/jbuffin/admiral/internal/ships"
)

func (f *fixture) alias() string {
	f.t.Helper()
	alias := filepath.Join(filepath.Dir(f.work), "alias")
	if err := os.Symlink(f.work, alias); err != nil {
		f.t.Skip("no symlinks here:", err)
	}
	return alias
}

func (f *fixture) shipIn(dir string, launched time.Time) {
	f.ships = append(f.ships, ships.Ship{Fleet: "work", Harness: "claude", Dir: dir,
		Status: ships.StatusUnderway, Launched: launched.UTC().Format(time.RFC3339)})
}

func TestShipsHereCountsAShipWhoseDirectoryIsAnotherSpelling(t *testing.T) {
	f := newFixture(t)
	f.repo("a")
	f.ships = append(f.ships, ships.Ship{Fleet: "work", Harness: "claude", Dir: filepath.Join(f.alias(), "a"),
		Status: ships.StatusUnderway, Launched: time.Now().UTC().Format(time.RFC3339)})
	if got := f.dirs("work", "claude", "", "").Entries; len(got) != 2 || got[0].ShipsHere != 1 {
		t.Errorf("entries = %+v, want one ship in the checkout", got)
	}
}

func TestTheLastUsedDirectoryIsPreselectedUnderAnotherSpelling(t *testing.T) {
	f := newFixture(t)
	a := f.repo("a")
	f.repo("b")
	f.state.SetLastDir("work", "claude", filepath.Join(f.alias(), "a"))
	if dir, why := f.dirs("work", "claude", "", "").pick(); dir != a || why != "last_used" {
		t.Errorf("selected %q (%s), want the listed path %q (last_used)", dir, why, a)
	}
}

func TestADirectoryUsedUnderAnotherSpellingSortsAsRecentlyUsed(t *testing.T) {
	f := newFixture(t)
	a := f.repo("a")
	b := f.repo("b")
	f.shipIn(a, time.Now().Add(-time.Hour))
	f.state.SetLastDir("work", "codex", filepath.Join(f.alias(), "b"))
	if got := f.dirs("work", "claude", "", "").paths(); len(got) == 0 || got[0] != b {
		t.Errorf("entries = %v, want %q first", got, b)
	}
}

func TestALiveShipUnderAnotherSpellingSortsItsDirectoryAsRecentlyUsed(t *testing.T) {
	f := newFixture(t)
	a := f.repo("a")
	b := f.repo("b")
	f.shipIn(a, time.Now().Add(-time.Hour))
	f.shipIn(filepath.Join(f.alias(), "b"), time.Now())
	if got := f.dirs("work", "claude", "", "").paths(); len(got) == 0 || got[0] != b {
		t.Errorf("entries = %v, want %q first", got, b)
	}
}

func TestCheckoutAcceptsAnotherSpellingOfAListedCheckout(t *testing.T) {
	f := newFixture(t)
	f.repo("a")
	fleet, ok := f.cfg.Current().Fleet("work")
	if !ok {
		t.Fatal("no fleet work")
	}
	s := &launchorders.Service{Home: f.home, Config: f.cfg, State: f.state}
	if !s.Checkout(fleet, filepath.Join(f.alias(), "a")) {
		t.Error("Checkout = false, want the checkout accepted")
	}
}
