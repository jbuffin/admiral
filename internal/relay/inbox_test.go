package relay_test

// What this Admiral holds of each paired station's inbox items and attention entries.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/relay"
)

// inboxFrame is an inbox message holding one item per id, each claiming another station.
func inboxFrame(ids ...string) string {
	list := []map[string]any{}
	for _, id := range ids {
		list = append(list, map[string]any{"id": id, "session": "saltpaw", "station": bID})
	}
	b, _ := json.Marshal(map[string]any{"type": "inbox", "items": list})
	return string(b)
}

func attentionFrame(count int, key string) string {
	return fmt.Sprintf(`{"type":"attention","station":%q,"count":%d,"entries":[[%q]],"unread":["stack:dory"]}`, bID, count, key)
}

func heldItems(t *testing.T, r *relay.Relay) []string {
	t.Helper()
	out := []string{}
	for _, raw := range r.Items() {
		var it struct{ Station, ID string }
		if err := json.Unmarshal(raw, &it); err != nil {
			t.Errorf("a relayed item is not JSON: %v: %.200s", err, raw)
		}
		out = append(out, it.Station+"/"+it.ID)
	}
	return out
}

type watched struct {
	*running
	items, attention chan struct{}
	delay            delays
}

// watch follows one station paired as aID, with the reconnect delay in the test's hands.
func watch(t *testing.T, f *fakeStation, edit func(*relay.Relay)) *watched {
	t.Helper()
	stations := &paired{}
	stations.set(f.paired(aID, "fake-token-call-a"))
	w := &watched{items: make(chan struct{}, 1), attention: make(chan struct{}, 1), delay: newDelays()}
	signal := func(ch chan struct{}) func() {
		return func() {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	w.running = start(t, stations, func(r *relay.Relay) {
		r.After, r.ItemsChanged, r.AttentionChanged = w.delay.after, signal(w.items), signal(w.attention)
		if edit != nil {
			edit(r)
		}
	})
	return w
}

// waitItems waits, ItemsChanged by ItemsChanged, until exactly these "station/id" items are held.
func (w *watched) waitItems(want ...string) {
	w.t.Helper()
	for {
		got := heldItems(w.t, w.r)
		if slices.Equal(got, want) {
			return
		}
		select {
		case <-w.items:
		case <-w.ctx.Done():
			w.t.Fatalf("holding items %.200q, want %q", fmt.Sprint(got), want)
		}
	}
}

func (w *watched) waitAttention(want ...attention.Remote) {
	w.t.Helper()
	for {
		got := w.r.Attention()
		if len(got) == len(want) && (len(want) == 0 || reflect.DeepEqual(got, want)) {
			return
		}
		select {
		case <-w.attention:
		case <-w.ctx.Done():
			w.t.Fatalf("holding attention %+v, want %+v", got, want)
		}
	}
}

func fromA(count int, key string) attention.Remote {
	return attention.Remote{Station: aID, Count: count, Entries: [][]string{{key}}, Unread: []string{"stack:dory"}}
}

func TestHoldsAStationsItemsAndAttentionUnderItsPairedID(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(int) []string {
		return []string{inboxFrame("q1", "q2"), attentionFrame(2, "item:saltpaw/q1")}
	})
	w := watch(t, f, nil)
	w.waitItems(aID+"/q1", aID+"/q2")
	w.waitAttention(fromA(2, "item:saltpaw/q1"))
}

func TestANewInboxOrAttentionMessageFiresItsChangeCallback(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(int) []string {
		return []string{inboxFrame("q1"), attentionFrame(1, "item:saltpaw/q1")}
	})
	w := watch(t, f, nil)
	l := recv(t, w.ctx, f.links, "a connection")
	w.waitItems(aID + "/q1")
	w.waitAttention(fromA(1, "item:saltpaw/q1"))
	for what, c := range map[string]struct {
		frame string
		fired chan struct{}
	}{
		"items":     {inboxFrame("q2"), w.items},
		"attention": {attentionFrame(2, "item:saltpaw/q2"), w.attention},
	} {
		select {
		case <-c.fired:
		default:
		}
		l.send <- c.frame
		recv(t, w.ctx, c.fired, "the "+what+" change callback")
	}
}

func TestADroppedStationsItemsAndAttentionAreClearedUntilItSendsThemAgain(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(n int) []string {
		if n == 1 {
			return []string{inboxFrame("q1"), attentionFrame(1, "item:saltpaw/q1")}
		}
		return []string{shipsFrame(aID + "/back")}
	})
	w := watch(t, f, nil)
	l := recv(t, w.ctx, f.links, "a connection")
	w.waitItems(aID + "/q1")
	w.waitAttention(fromA(1, "item:saltpaw/q1"))
	close(l.drop)
	recv(t, w.ctx, w.delay.asked, "a reconnect delay")
	w.waitItems()
	w.waitAttention()
	select {
	case w.delay.fire <- time.Time{}:
	case <-w.ctx.Done():
		t.Fatal("nothing waited on the delay")
	}
	w.waitHeld(aID + "/back")
	if got := w.r.Attention(); len(got) != 0 {
		t.Errorf("attention %+v on a connection that has sent none", got)
	}
}

func TestAnInboxOrAttentionMessageItCannotHoldKeepsTheLastOneAndTheConnection(t *testing.T) {
	t.Parallel()
	big := inboxFrame("big" + strings.Repeat("g", inbox.MaxStationBytes))
	for name, bad := range map[string]string{
		"items not a list":      `{"type":"inbox","items":{"id":"q9"}}`,
		"an item not an object": `{"type":"inbox","items":["q9"]}`,
		"too many items":        inboxFrame("1", "2", "3", "4"),
		"over the byte cap":     big,
		"attention malformed":   `{"type":"attention","count":"many","entries":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeStation(t, func(int) []string {
				return []string{shipsFrame(aID + "/saltpaw"), inboxFrame("q1"), attentionFrame(1, "item:saltpaw/q1")}
			})
			w := watch(t, f, func(r *relay.Relay) { r.MaxItems = 3 })
			l := recv(t, w.ctx, f.links, "a connection")
			w.waitItems(aID + "/q1")
			w.waitAttention(fromA(1, "item:saltpaw/q1"))
			l.send <- bad
			// Read on the same connection after the bad message, so it was survived.
			l.send <- shipsFrame(aID+"/saltpaw", aID+"/dory")
			w.waitHeld(aID+"/saltpaw", aID+"/dory")
			w.waitItems(aID + "/q1")
			w.waitAttention(fromA(1, "item:saltpaw/q1"))
		})
	}
}
