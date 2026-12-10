package attention_test

// A station's offline line is an Inbox item that never counts.

import (
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestAnOfflineLineIsListedButNeverCounted(t *testing.T) {
	s := &inbox.Service{Home: t.TempDir(), Hub: server.NewHub()}
	const station = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := s.StationWentOffline(station, "Mac Studio", time.Date(2026, 12, 9, 12, 2, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var lines []inbox.Item
	for _, it := range s.List() {
		if strings.HasPrefix(it.ID, "offline-") {
			lines = append(lines, it)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("the Inbox lists %d offline lines, want 1", len(lines))
	}
	if got := attention.Count(nil, s.List()); got != 0 {
		t.Errorf("Count = %d with only an offline line, want 0", got)
	}
	svc := &attention.Service{
		Hub:   server.NewHub(),
		Home:  t.TempDir(),
		Ships: func() []ships.Ship { return nil },
		Items: s.List,
	}
	if got := svc.Badge(nil, nil); got != 0 {
		t.Errorf("Badge = %d with only an offline line, want 0", got)
	}
}
