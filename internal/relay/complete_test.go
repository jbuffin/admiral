package relay_test

// Which stations' lists this Admiral holds whole, which is what lets a page close a notice for an entry not listed.

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func complete(frame string) string {
	return strings.Replace(frame, `{`, `{"complete":true,`, 1)
}

// waitComplete waits, change by change, until the ships and items of exactly these stations are held whole.
func (w *watched) waitComplete(ships, items []string) {
	w.t.Helper()
	for {
		gotShips, gotItems := w.r.ShipsComplete(), w.r.ItemsComplete()
		if slices.Equal(gotShips, ships) && slices.Equal(gotItems, items) {
			return
		}
		select {
		case <-w.items:
		case <-w.changed:
		case <-w.ctx.Done():
			w.t.Fatalf("holding whole the ships of %q and items of %q, want %q and %q", gotShips, gotItems, ships, items)
		}
	}
}

func TestAStationsCompleteListsAreHeldWholeEvenWhenEmptyAndOnlyWhileItIsConnected(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, nil)
	w := watch(t, f, nil)
	l := recv(t, w.ctx, f.links, "the station's connection")
	none, a := []string(nil), []string{aID}

	l.send <- shipsFrame()
	l.send <- inboxFrame()
	l.send <- inboxFrame("mark")
	w.waitItems(aID + "/mark")
	w.waitComplete(none, none)

	l.send <- complete(shipsFrame())
	w.waitComplete(a, none)
	l.send <- complete(inboxFrame())
	w.waitComplete(a, a)

	l.send <- inboxFrame()
	w.waitComplete(a, none)
	l.send <- complete(inboxFrame())
	w.waitComplete(a, a)

	close(l.drop)
	recv(t, w.ctx, w.delay.asked, "a reconnect delay")
	w.waitComplete(none, none)

	w.delay.fire <- time.Time{}
	l = recv(t, w.ctx, f.links, "the station's next connection")
	w.waitComplete(none, none)
	l.send <- complete(shipsFrame())
	l.send <- complete(inboxFrame())
	w.waitComplete(a, a)
}

func TestAStationsShipsAreReadWithWhetherTheyAreWhole(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, nil)
	w := watch(t, f, nil)
	l := recv(t, w.ctx, f.links, "the station's connection")
	held := func(when string, n int, whole bool) {
		t.Helper()
		if got, ok := w.r.Held(aID); len(got) != n || ok != whole {
			t.Errorf("%s: Held = %d ships, whole %v; want %d, %v", when, len(got), ok, n, whole)
		}
	}

	l.send <- shipsFrame(aID + "/saltpaw")
	l.send <- inboxFrame("mark")
	w.waitItems(aID + "/mark")
	held("listed, not whole", 1, false)

	l.send <- complete(shipsFrame(aID + "/saltpaw"))
	w.waitComplete([]string{aID}, nil)
	held("whole", 1, true)

	if got, ok := w.r.Held("44444444444444444444444444444444"); len(got) != 0 || ok {
		t.Errorf("an unknown station: Held = %d ships, whole %v; want none", len(got), ok)
	}
}

func TestAStationsListedItemsAreReadWithWhetherTheyAreWhole(t *testing.T) {
	t.Parallel()
	f := newFakeStation(t, nil)
	w := watch(t, f, nil)
	l := recv(t, w.ctx, f.links, "the station's connection")
	listed := func(station string, n int, whole bool) {
		t.Helper()
		items, got := w.r.ListedItems(station)
		if len(items) != n || got != whole {
			t.Errorf("ListedItems(%s) = %d items, whole %t, want %d, %t", station, len(items), got, n, whole)
		}
	}
	listed(aID, 0, false)

	l.send <- complete(shipsFrame())
	w.waitComplete([]string{aID}, nil)
	listed(aID, 0, false) // it has not listed its items on this connection
	l.send <- complete(inboxFrame("mark"))
	w.waitItems(aID + "/mark")
	w.waitComplete([]string{aID}, []string{aID})
	listed(aID, 1, true)
	listed(bID, 0, false)

	close(l.drop)
	recv(t, w.ctx, w.delay.asked, "a reconnect delay")
	if _, whole := w.r.ListedItems(aID); whole {
		t.Error("a station that dropped still lists its items whole")
	}
}
