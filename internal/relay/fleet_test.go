package relay_test

// A fleet opened on another station is relayed to it, and only that fleet's pushes come back.

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func fleetMsg(typ, fleet, station string) msg {
	m := msg{"type": typ, "fleet": fleet}
	if station != "" {
		m["station"] = station
	}
	return m
}

func openFleet(fleet, station string) msg  { return fleetMsg("fleet_open", fleet, station) }
func closeFleet(fleet, station string) msg { return fleetMsg("fleet_close", fleet, station) }

func chatPush(fleet, mark string) msg {
	return msg{"type": "chat", "fleet": fleet, "running": false, "messages": []any{}, "mark": mark}
}

func sourcesPush(mark string) msg {
	return msg{"type": "sources", "sources": []any{map[string]any{"key": "github", "fleet": "w"}}, "mark": mark}
}

// wantFleets reads len(want) messages and wants these "type fleet ship", in any order.
func wantFleets(t *testing.T, l *convLink, want ...string) {
	t.Helper()
	var got []string
	for range want {
		m := l.next(t)
		got = append(got, fmt.Sprintf("%v %v %v", m["type"], m["fleet"], m["ship"]))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the station got %q, want %q", got, want)
	}
}

func TestAFleetOpenReachesItsStationWithTheStationsToken(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	br := bd.browser(t)
	br.say(t, openFleet("w", bID))
	bd.reachedHereOnly(t, br)
	l := b.link(t)
	l.want(t, openFleet("w", ""))
	if a := l.header.Get("Authorization"); l.path != "/ws/v1" || a != "Bearer "+boardToken {
		t.Errorf("the station was dialled at %s with Authorization %q", l.path, a)
	}
}

func TestARelayedFleetsPushesCarryTheStationTheyCameFrom(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openFleet("w", bID))
	l := b.link(t)
	claimed := chatPush("w", "chat")
	claimed["station"] = "a-station-b-claims-to-be"
	claimed["added_later"] = true
	for _, sent := range []msg{claimed, sourcesPush("sources"), fleetMsg("fleet_opened", "w", "")} {
		l.say(t, sent)
		want := maps.Clone(sent)
		want["station"] = bID
		got, _ := json.Marshal(br.next(t))
		if w, _ := json.Marshal(want); string(got) != string(w) {
			t.Errorf("the browser got %s, want %s", got, w)
		}
	}
}

func TestOnlyTheOpenedFleetsPushesAreForwarded(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openFleet("w", bID))
	l := b.link(t)
	for _, m := range []msg{
		chatPush("other", "unopened fleet"),
		fleetMsg("fleet_opened", "other", ""),
		{"type": "chat", "Fleet": "w", "mark": "capitalised key"},
		{"type": "hello", "mark": "hello"},
		{"type": "ships", "ships": []any{}, "mark": "ships"},
		{"type": "config", "mark": "config"},
		{"type": "attention", "fleet": "w", "mark": "attention"},
		pushMsg("saltpaw", "", "unopened ship"),
	} {
		l.say(t, m)
	}
	l.say(t, chatPush("w", "held"))
	br.wantPush(t, "held")
}

func TestNoSourcesAreForwardedWithNoFleetOpen(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openMsg("saltpaw", "", bID))
	l := b.link(t)
	br.say(t, openFleet("w", bID))
	br.say(t, closeFleet("w", bID))
	l.want(t, openMsg("saltpaw", "", ""))
	l.want(t, openFleet("w", ""))
	l.want(t, closeFleet("w", ""))
	l.say(t, sourcesPush("no fleet held"))
	l.say(t, chatPush("w", "closed fleet"))
	l.say(t, pushMsg("saltpaw", "", "conversation"))
	br.wantPush(t, "conversation")
}

func TestClosingTheLastFleetClosesTheSocket(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openFleet("w", bID))
	l := b.link(t)
	l.want(t, openFleet("w", ""))
	br.say(t, openFleet("x", bID))
	l.want(t, openFleet("x", ""))
	br.say(t, closeFleet("x", bID))
	l.want(t, closeFleet("x", ""))
	l.say(t, chatPush("x", "closed"))
	l.say(t, chatPush("w", "still open"))
	br.wantPush(t, "still open")
	br.say(t, closeFleet("w", bID))
	l.want(t, closeFleet("w", ""))
	l.gone(t, "closing the last fleet")
}

func TestTheSocketStaysWhileItHoldsAFleetOrAConversation(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ first, then, kept msg }{
		"the fleet stays": {closeMsg("saltpaw", "", bID), closeFleet("w", bID), chatPush("w", "kept")},
		"the ship stays":  {closeFleet("w", bID), closeMsg("saltpaw", "", bID), pushMsg("saltpaw", "", "kept")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			br := newConvBoard(t, b).browser(t)
			br.say(t, openMsg("saltpaw", "", bID))
			l := b.link(t)
			br.say(t, openFleet("w", bID))
			wantFleets(t, l, "conversation_open <nil> saltpaw", "fleet_open w <nil>")
			br.say(t, c.first)
			l.next(t)
			l.say(t, c.kept)
			br.wantPush(t, "kept")
			br.say(t, c.then)
			l.next(t)
			l.gone(t, "closing the last open")
			if n := len(b.dials); n != 1 {
				t.Errorf("the station was dialled %d times, want one socket for both", n)
			}
		})
	}
}

func TestADroppedSocketIsRedialledAndEveryHeldFleetOpenSentAgain(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b, immediately).browser(t)
	br.say(t, openFleet("w", bID))
	l := b.link(t)
	br.say(t, openFleet("x", bID))
	br.say(t, openFleet("closed", bID))
	br.say(t, openMsg("saltpaw", "", bID))
	for range 4 {
		l.next(t)
	}
	br.say(t, closeFleet("closed", bID))
	l.want(t, closeFleet("closed", ""))
	_ = l.c.CloseNow()
	again := b.link(t)
	wantFleets(t, again, "conversation_open <nil> saltpaw", "fleet_open w <nil>", "fleet_open x <nil>")
	again.say(t, chatPush("w", "after"))
	br.wantPush(t, "after")
}

func TestASeventeenthFleetClosesTheOldestOnTheStation(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	br := newConvBoard(t, b).browser(t)
	br.say(t, openFleet("f01", bID))
	l := b.link(t)
	l.want(t, openFleet("f01", ""))
	for i := 2; i <= 16; i++ {
		fleet := fmt.Sprintf("f%02d", i)
		br.say(t, openFleet(fleet, bID))
		l.want(t, openFleet(fleet, ""))
	}
	br.say(t, openFleet("f17", bID))
	wantFleets(t, l, "fleet_close f01 <nil>", "fleet_open f17 <nil>")
	l.say(t, chatPush("f01", "dropped"))
	l.say(t, chatPush("f02", "kept"))
	br.wantPush(t, "kept")
}

func TestAFleetOpenForThisStationIsServedHere(t *testing.T) {
	t.Parallel()
	for name, station := range map[string]string{"no station": "", "own ID": selfID} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newConvStation(t, nil)
			bd := newConvBoard(t, b)
			br := bd.browser(t)
			for _, m := range []msg{openFleet("w", station), closeFleet("w", station)} {
				br.say(t, m)
				if got := recv(t, testCtx(t), bd.local, "the local handler"); !maps.Equal(got, m) {
					t.Errorf("the local handler was given %v, want %v", got, m)
				}
			}
			// Another station's fleet still goes there, so this one's messages were told apart from it.
			br.say(t, openFleet("later", aID))
			bd.bystander.link(t).want(t, openFleet("later", ""))
			b.undialled(t, "a third station")
		})
	}
}

func TestAFleetOpenAddressedElsewhereOrBadlyIsIgnored(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	br := bd.browser(t)
	br.say(t, openFleet("w", strings.Repeat("d", 32)))
	br.say(t, openFleet("w", cID))
	br.say(t, msg{"type": "fleet_open", "station": bID})
	br.say(t, msg{"type": "fleet_open", "station": bID, "fleet": 7})
	br.say(t, msg{"type": "fleet_open", "station": 7, "fleet": "w"})
	bd.reachedHereOnly(t, br)
	br.say(t, openFleet("good", bID))
	b.link(t).want(t, openFleet("good", ""))
	bd.joining.undialled(t, "a station that hasn't finished joining")
	bd.bystander.undialled(t, "another station")
}

func TestAStationsOwnFleetOpenIsNeverRelayedForIt(t *testing.T) {
	t.Parallel()
	b := newConvStation(t, nil)
	bd := newConvBoard(t, b)
	station := bd.browser(t, "X-Test-Station", aID)
	station.say(t, openFleet("from-a-station", bID))
	// The local open after it reaching the handler says the one before was dealt with.
	bd.reachedHereOnly(t, station)
	window := bd.browser(t)
	window.say(t, openFleet("from-a-window", bID))
	b.link(t).want(t, openFleet("from-a-window", ""))
	if n := len(b.dials); n != 1 {
		t.Errorf("the station was dialled %d times, want once, for the window alone", n)
	}
}
