package inbox_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/inbox"
)

// nextInboxFields is the next inbox message.
func nextInboxFields(t *testing.T, c *websocket.Conn) map[string]json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("no inbox message: %v", err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if string(m["type"]) == `"inbox"` {
			return m
		}
	}
}

func TestAStationIsToldItsListIsCompleteOnlyOnceScannedAndSentWhole(t *testing.T) {
	v := newStationInbox(t)
	station := v.dial("/ws/v1", http.Header{"X-Test-Station": {otherStation}})
	if got := string(nextInboxFields(t, station)["complete"]); got != "false" {
		t.Errorf("before the first scan: complete = %s, want false", got)
	}
	v.s.Refresh()
	if got := string(nextInboxFields(t, station)["complete"]); got != "true" {
		t.Errorf("after the first scan of an empty Inbox: complete = %s, want true", got)
	}
	// Items under the file cap that together pass the message cap.
	const size = 900 << 10
	for i := range inbox.MaxStationBytes/size + 1 {
		it := question("big"+strconv.Itoa(i), "2026-10-22T10:00:00Z")
		it["pad"] = strings.Repeat("x", size)
		writeItem(t, shipDir(t, v.home, "s1"), "big"+strconv.Itoa(i)+".json", it)
	}
	// Refresh sends the message before it returns, and one this large needs a reader.
	done := make(chan struct{})
	go func() { defer close(done); v.s.Refresh() }()
	t.Cleanup(func() { <-done })
	if got := string(nextInboxFields(t, station)["complete"]); got != "false" {
		t.Errorf("with an item left out: complete = %s, want false", got)
	}
}

func TestAWindowIsToldWhichStationsInboxesAreHeldWhole(t *testing.T) {
	v := newStationInbox(t)
	whole := []string{}
	v.s.StationComplete = func() []string { return whole }
	window := v.dial("/ws/v1", nil)
	if got := string(nextInboxFields(t, window)["complete_stations"]); got != "[]" {
		t.Errorf("complete_stations = %s, want []", got)
	}
	whole = []string{otherStation}
	v.s.StationItemsChanged()
	if got := string(nextInboxFields(t, window)["complete_stations"]); got != `["`+otherStation+`"]` {
		t.Errorf("complete_stations = %s", got)
	}
}
