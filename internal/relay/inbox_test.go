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

// attentionFrame is an attention message of count entries, each viewed by key.
func attentionFrame(count int, key string) string {
	entries, _ := json.Marshal(slices.Repeat([][]string{{key}}, count))
	return fmt.Sprintf(`{"type":"attention","station":%q,"count":%d,"entries":%s,"unread":["stack:dory"]}`, bID, count, entries)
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
	return attention.Remote{Station: aID, Count: count, Entries: slices.Repeat([][]string{{key}}, count), Unread: []string{"stack:dory"}}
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

func TestAStationsAdmiralMadeItemsAreHeldAndCounted(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, func(int) []string {
		return []string{
			`{"type":"inbox","items":[{"id":"n1","session":"_admiral"},{"id":"q1","session":"saltpaw"},{"id":"n2","session":"_ADMIRAL"}]}`,
			`{"type":"attention","count":3,"entries":[["item:_admiral/n1"],["item:saltpaw/q1"],["item:_Admiral/n2"]],"unread":["stack:dory"]}`,
		}
	})
	w := watch(t, f, nil)
	w.waitItems(aID+"/n1", aID+"/q1", aID+"/n2")
	w.waitAttention(attention.Remote{Station: aID, Count: 3,
		Entries: [][]string{{"item:_admiral/n1"}, {"item:saltpaw/q1"}, {"item:_Admiral/n2"}}, Unread: []string{"stack:dory"}})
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

func TestADroppedStationsItemsAndAttentionAreKeptUntilItSendsThemAgain(t *testing.T) {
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
	// The reconnect is parked in the delay, so nothing can race these.
	if got, want := heldItems(t, w.r), []string{aID + "/q1"}; !slices.Equal(got, want) {
		t.Errorf("holding items %q after the drop, want %q kept", got, want)
	}
	if got, want := w.r.Attention(), []attention.Remote{fromA(1, "item:saltpaw/q1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("attention %+v after the drop, want %+v kept", got, want)
	}
	select {
	case w.delay.fire <- time.Time{}:
	case <-w.ctx.Done():
		t.Fatal("nothing waited on the delay")
	}
	w.waitHeld(aID + "/back")
	// It has returned but sent no items or attention yet, so the last ones stand.
	if got, want := heldItems(t, w.r), []string{aID + "/q1"}; !slices.Equal(got, want) {
		t.Errorf("holding items %q on a connection that has sent none, want %q", got, want)
	}
	if got, want := w.r.Attention(), []attention.Remote{fromA(1, "item:saltpaw/q1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("attention %+v on a connection that has sent none, want %+v", got, want)
	}
	l2 := recv(t, w.ctx, f.links, "the second connection")
	l2.send <- inboxFrame("q2")
	l2.send <- attentionFrame(2, "item:saltpaw/q2")
	w.waitItems(aID + "/q2")
	w.waitAttention(fromA(2, "item:saltpaw/q2"))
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
		"count not its entries": `{"type":"attention","count":9,"entries":[["item:saltpaw/q9"]]}`,
		"too many entries":      attentionFrame(6, "item:saltpaw/q9"),
		"too many unread":       `{"type":"attention","count":0,"entries":[],"unread":["a","b","c","d","e"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeStation(t, func(int) []string {
				return []string{shipsFrame(aID + "/saltpaw"), inboxFrame("q1"), attentionFrame(1, "item:saltpaw/q1")}
			})
			w := watch(t, f, func(r *relay.Relay) { r.MaxItems, r.MaxShips = 3, 2 })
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

func TestRemovingAStationDropsItsItems(t *testing.T) {
	t.Parallel()
	a := newFakeStation(t, func(int) []string { return []string{inboxFrame("q1")} })
	b := newFakeStation(t, func(int) []string { return []string{inboxFrame("q2")} })
	stations := &paired{}
	stations.set(a.paired(aID, "fake-token-call-a"), b.paired(bID, "fake-token-call-b"))
	changed := make(chan struct{}, 1)
	w := &watched{items: changed}
	w.running = start(t, stations, func(r *relay.Relay) {
		r.ItemsChanged = func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	})
	w.waitItems(aID+"/q1", bID+"/q2")
	// Drop the signals of the items arriving, so the next one is the removal's.
	select {
	case <-changed:
	default:
	}
	stations.set(b.paired(bID, "fake-token-call-b"))
	recv(t, w.ctx, changed, "ItemsChanged telling of the removal")
	w.waitItems(bID + "/q2")
}
