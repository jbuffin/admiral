package state

import (
	"os"
	"path/filepath"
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
