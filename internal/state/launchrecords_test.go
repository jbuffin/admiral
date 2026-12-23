package state

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestALaunchRecordOutlivesItsShipAndARestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	first := LaunchRecord{Session: "saltpaw", Launched: at, Fleet: "work", SkillKind: "commodore",
		Issues: []string{"https://github.com/acme/widgets/issues/41"}, Run: "run-7",
		PRs: []string{"https://github.com/acme/widgets/pull/7"}, Updated: at}
	// A reused ship name is another ship.
	second := first
	second.Launched, second.Inherited = at.Add(time.Hour), first.PRs
	for _, b := range []LaunchRecord{first, second} {
		if err := s.SetLaunchRecord(b); err != nil {
			t.Fatal(err)
		}
	}
	// Both drop only a ship they know something of.
	for _, forget := range []func(){func() { s.ForgetShip("saltpaw") }, func() { s.KeepShips(nil) }} {
		if err := s.SetFirstLaunch("saltpaw", second.Launched); err != nil {
			t.Fatal(err)
		}
		forget()
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	got := s.LaunchRecords()
	slices.SortFunc(got, func(a, b LaunchRecord) int { return a.Launched.Compare(b.Launched) })
	if want := []LaunchRecord{first, second}; !reflect.DeepEqual(got, want) {
		t.Errorf("records after a restart = %+v, want %+v", got, want)
	}
}

func TestLaunchRecordsOfShipsThatAreOverArePruned(t *testing.T) {
	t.Parallel()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	pr := []string{"https://github.com/acme/widgets/pull/7"}
	for _, b := range []LaunchRecord{
		{Session: "over-empty", Updated: now},
		{Session: "over-recent", PRs: pr, Updated: now.Add(-29 * day)},
		{Session: "over-old", PRs: pr, Updated: now.Add(-31 * day)},
		{Session: "live-empty", Updated: now.Add(-31 * day)},
		{Session: "live-old", PRs: pr, Updated: now.Add(-31 * day)},
	} {
		b.Launched, b.Fleet = now.Add(-40*day), "work"
		if err := s.SetLaunchRecord(b); err != nil {
			t.Fatal(err)
		}
	}

	over := func(b LaunchRecord) bool {
		return b.Session == "over-empty" || b.Session == "over-recent" || b.Session == "over-old"
	}
	s.PruneLaunchRecords(over, now)

	var got []string
	for _, b := range s.LaunchRecords() {
		got = append(got, b.Session)
	}
	slices.Sort(got)
	if want := []string{"live-empty", "live-old", "over-recent"}; !slices.Equal(got, want) {
		t.Errorf("records left = %v, want %v", got, want)
	}
}
