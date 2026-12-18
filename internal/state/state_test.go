package state

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCloseWritesThePendingChangeAndNothingAfterIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.SetLastDir("work", "claude", "/src/widgets")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, FileName)
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "/src/widgets") {
		t.Fatalf("state.json after Close = %q, %v; want the change written", raw, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.SetLastDir("work", "claude", "/src/gadgets")
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("state.json was written after Close: %v", err)
	}
}

func TestAShipsFirstLaunchSurvivesARestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := s.SetFirstLaunch("saltpaw", at); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := again.FirstLaunch("saltpaw"); !ok || !got.Equal(at) {
		t.Errorf("FirstLaunch after reopening = %v %v, want %v", got, ok, at)
	}
}

func wantLaunchedOn(t *testing.T, s *Store, session string, want ...string) {
	t.Helper()
	got := slices.Sorted(slices.Values(s.LaunchedOn(session)))
	if !slices.Equal(got, want) {
		t.Errorf("LaunchedOn(%q) = %q, want %q", session, got, want)
	}
}

// reopen closes the store and reads the file back, as a restart does.
func reopen(t *testing.T, s *Store, dir string) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	return again
}

func TestWhatAShipWasLaunchedOnSurvivesARestartAndOnlyAResetReplacesIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const a, b, c = "https://github.com/acme/widgets/pull/1", "https://github.com/acme/widgets/pull/2", "https://github.com/acme/widgets/stack/3"
	if err := s.AddLaunchedOn("saltpaw", a); err != nil {
		t.Fatal(err)
	}
	if err := s.AddLaunchedOn("saltpaw", a, b); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, dir)
	wantLaunchedOn(t, s, "saltpaw", a, b)

	if err := s.ResetLaunchedOn("saltpaw", []string{c}); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, s, dir)
	wantLaunchedOn(t, s, "saltpaw", c)

	if err := s.ResetLaunchedOn("saltpaw", nil); err != nil {
		t.Fatal(err)
	}
	wantLaunchedOn(t, reopen(t, s, dir), "saltpaw")
}

func TestWhatAShipWasLaunchedOnIsForgottenWithTheShip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/acme/widgets/pull/1"
	// Each holds the record and nothing else.
	for _, session := range []string{"kept", "gone", "dismissed"} {
		if err := s.AddLaunchedOn(session, url); err != nil {
			t.Fatal(err)
		}
	}

	s.KeepShips(map[string]bool{"kept": true, "dismissed": true})
	s.ForgetShip("dismissed")

	s = reopen(t, s, dir)
	wantLaunchedOn(t, s, "kept", url)
	wantLaunchedOn(t, s, "gone")
	wantLaunchedOn(t, s, "dismissed")
}

func TestAShipsCodexThreadSurvivesARestartAndGoesWithTheShip(t *testing.T) {
	dir := t.TempDir()
	open := func() *Store {
		t.Helper()
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := func(s *Store, session, launched, thread string) {
		t.Helper()
		if got, ok := s.CodexThread(session, launched); got != thread || ok != (thread != "") {
			t.Errorf("CodexThread(%s, %s) = %q, %v, want %q", session, launched, got, ok, thread)
		}
	}
	s := open()
	for _, name := range []string{"forgotten", "pruned", "kept"} {
		if err := s.SetCodexThread(name, "L1", "thread-"+name); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s = open()
	want(s, "kept", "L1", "thread-kept")
	want(s, "kept", "L2", "") // a ship relaunched under the name never reads the old thread
	s.ForgetShip("forgotten")
	want(s, "forgotten", "L1", "")
	s.KeepShips(map[string]bool{"kept": true})
	want(s, "pruned", "L1", "")
	s.Close()

	s = open()
	defer s.Close()
	want(s, "forgotten", "L1", "")
	want(s, "pruned", "L1", "")
	want(s, "kept", "L1", "thread-kept")
}
