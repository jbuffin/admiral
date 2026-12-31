package inbox

// A removed station's offline line leaves the Inbox with it.

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/server"
)

func TestARemovedStationsOfflineLineLeavesTheInbox(t *testing.T) {
	t.Parallel()
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	drop(t, s, stationA, t0)
	drop(t, s, stationB, t0.Add(time.Minute))

	if err := s.StationRemoved(stationA); err != nil {
		t.Fatal(err)
	}

	if got := facts(t, onlyLine(t, s)); got.Station != stationB {
		t.Errorf("the line left is %s's, want only %s's", got.Station, stationB)
	}
}

func TestRemovingAStationThatWasNeverOfflineNeedsNoInboxYet(t *testing.T) {
	t.Parallel()
	s := &Service{Home: t.TempDir(), Hub: server.NewHub()}
	if err := s.StationRemoved(stationA); err != nil {
		t.Errorf("StationRemoved on a home with no Inbox = %v, want none", err)
	}
}
