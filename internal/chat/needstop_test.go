package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

// stopBook is the ships list the rig serves and the stop answers it was asked for.
type stopBook struct {
	mu    sync.Mutex
	list  []ships.Ship
	calls []stopCall
	err   error
}

type stopCall struct {
	Session string
	Answer  ships.StopAnswer
}

func (r *needRig) listShips() []ships.Ship {
	r.stops.mu.Lock()
	defer r.stops.mu.Unlock()
	return slices.Clone(r.stops.list)
}

// setShips replaces the ships the rig lists and tells the poster, as a change in the ships' list does.
func (r *needRig) setShips(list ...ships.Ship) {
	r.stops.mu.Lock()
	r.stops.list = list
	r.stops.mu.Unlock()
	if r.svc != nil {
		r.svc.ShipsChanged()
	}
}

func (r *needRig) answerStop(_ context.Context, session string, a ships.StopAnswer) error {
	r.stops.mu.Lock()
	defer r.stops.mu.Unlock()
	r.stops.calls = append(r.stops.calls, stopCall{session, a})
	return r.stops.err
}

func (r *needRig) failStops(err error) {
	r.stops.mu.Lock()
	defer r.stops.mu.Unlock()
	r.stops.err = err
}

func (r *needRig) stopCalls() []stopCall {
	r.stops.mu.Lock()
	defer r.stops.mu.Unlock()
	return slices.Clone(r.stops.calls)
}

// needing is a ship of the rig's fleets that waits on the prompt stopID for the reason; a plain stop stands by rather than needing you.
func needing(name, fleet, reason, stopID string) ships.Ship {
	status := ships.StatusNeedsYou
	if reason == "stop" {
		status = "standing_by" // a plain stop is standing by on the wire
	}
	return ships.Ship{Session: name, Name: name, Fleet: fleet, Harness: "claude", Status: status, Reason: reason,
		StopID: stopID, StopSince: "2026-11-20T10:00:00Z", Launched: "2026-11-20T09:00:00Z", FirstLaunched: "2026-11-20T09:00:00Z"}
}

// resumed is the same ship back at work: no reason, no stop.
func resumed(s ships.Ship) ships.Ship {
	s.Status, s.Reason, s.StopID, s.StopSince = ships.StatusUnderway, "", "", ""
	return s
}

// cardsFor is the cards served in the fleet's chat for the ship, oldest first.
func (r *needRig) cardsFor(fleet, ship string) []needEntry {
	r.t.Helper()
	var out []needEntry
	for _, c := range r.served(fleet) {
		if c.Card.Ship == ship {
			out = append(out, c)
		}
	}
	return out
}

// stopCardFor waits for the ship's one card and returns it.
func (r *needRig) stopCardFor(fleet, ship string) needEntry {
	r.t.Helper()
	var got []needEntry
	waitFor(r.t, "a need card for "+ship+" in the "+fleet+" chat", func() bool { got = r.cardsFor(fleet, ship); return len(got) > 0 })
	if len(got) != 1 {
		r.t.Fatalf("%s has %d need cards in the %s chat, want 1", ship, len(got), fleet)
	}
	return got[0]
}

func TestAPermissionPromptPostsOneCardWithItsToolInItsShipsFleet(t *testing.T) {
	r := newNeedRig(t)
	copilot := needing("s-home", "home", "notification:permission_prompt", "p-home")
	copilot.Harness = "copilot"
	r.setShips(needing("s-work", "work", "permission:Bash", "p-work"), copilot)
	r.start()

	c := r.stopCardFor("work", "s-work")
	if got := c.Card; got.ItemKind != "permission" || got.Item != "p-work" || got.State != NeedOpen || got.Tool != "Bash" || !got.Answerable {
		t.Errorf("work's card = %+v, want an open answerable permission card for tool Bash whose item is the stop id p-work", got)
	}
	if c.Text == "" || !safeCardID.MatchString(c.ID) {
		t.Errorf("card text %q and id %q, want a line of text and one URL path segment of [A-Za-z0-9_-]", c.Text, c.ID)
	}
	h := r.stopCardFor("home", "s-home")
	if got := h.Card; got.ItemKind != "permission" || got.Item != "p-home" || !got.Answerable {
		t.Errorf("home's card = %+v, want an answerable permission card for Copilot's notification:permission_prompt", got)
	}
	if n := len(r.waitLogged("work", 1)); n != 1 {
		t.Errorf("the work chat holds %d need cards, want only its own ship's", n)
	}
}

func TestAFinishedTurnPostsAStopCardAndAShipNotStartedPostsOneWithNoAnswer(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-work", "work", "stop", "t-1"), needing("s-home", "home", "not_started", "n-1"))
	r.start()

	if got := r.stopCardFor("work", "s-work").Card; got.ItemKind != "stop" || got.Item != "t-1" || got.State != NeedOpen || !got.Answerable {
		t.Errorf("work's card = %+v, want an open answerable stop card with the stop id t-1", got)
	}
	if got := r.stopCardFor("home", "s-home").Card; got.ItemKind != "not_started" || got.Item != "n-1" || got.State != NeedOpen || got.Answerable {
		t.Errorf("home's card = %+v, want an open not_started card with nothing to answer", got)
	}
}

func TestOtherNeedsYouReasonsAndShipsOutsideAFleetPostNoCard(t *testing.T) {
	r := newNeedRig(t)
	quiet := []ships.Ship{
		needing("q-question", "work", "question", "x1"), needing("q-crew", "work", "crew", "x2"), needing("q-idle", "work", "idle", "x3"),
		needing("q-unknown", "work", "unknown", "x4"), needing("q-bell", "work", "bell", "x5"),
		needing("q-elicit", "work", "notification:elicitation_dialog", "x6"), needing("q-idleprompt", "work", "notification:idle_prompt", "x7"),
		needing("_chat-work", "work", "permission:Bash", "x8"), needing("_admiral", "work", "stop", "x9"), needing("nofleet", "", "permission:Bash", "x10"),
	}
	r.setShips(append(quiet, needing("s-work", "work", "permission:Bash", "p1"))...)
	r.start()

	r.stopCardFor("work", "s-work")
	holdCards(t, 300*time.Millisecond, func() string {
		if n := len(r.logged("work")); n != 1 {
			return "the work chat holds a need card for a reason no card is posted for, for AdmiralBot's chat, for Admiral itself, or for a ship in no fleet"
		}
		return ""
	})
}

func TestAPermissionPromptAMenuCannotAnswerPostsACardWithNoAnswer(t *testing.T) {
	r := newNeedRig(t)
	codex := needing("q-codex", "work", "permission:WebSearch", "u4")
	codex.Harness = "codex"
	r.setShips(needing("q-ask", "work", "permission:AskUserQuestion", "u1"), needing("q-plan", "work", "permission:ExitPlanMode", "u2"),
		needing("q-bare", "work", "permission", "u3"), codex)
	r.start()

	for _, name := range []string{"q-ask", "q-plan", "q-bare", "q-codex"} {
		if got := r.stopCardFor("work", name).Card; got.ItemKind != "permission" || got.State != NeedOpen || got.Answerable {
			t.Errorf("%s's card = %+v, want an open permission card with nothing to answer: the menu is answered in the terminal", name, got)
		}
	}
}

func TestAStopWithNoIdentityYetPostsNoCardUntilItHasOne(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-work", "work", "permission:Bash", ""))
	r.start()
	r.setShips(needing("s-work", "work", "permission:Bash", ""), needing("s-home", "home", "stop", "t-1"))
	r.stopCardFor("home", "s-home")
	if n := len(r.logged("work")); n != 0 {
		t.Fatalf("the work chat holds %d cards for a stop with no id, want none", n)
	}
	r.setShips(needing("s-work", "work", "permission:Bash", "p-1"), needing("s-home", "home", "stop", "t-1"))
	if got := r.stopCardFor("work", "s-work").Card.Item; got != "p-1" {
		t.Errorf("the card's item = %q, want the stop id p-1 the ship got", got)
	}
}

func TestAnIdenticalPromptAfterAnEndedOneGetsItsOwnCardAndARestartPostsNothingTwice(t *testing.T) {
	r := newNeedRig(t)
	first := needing("s-work", "work", "permission:Bash", "p-1")
	r.setShips(first)
	r.start()
	one := r.stopCardFor("work", "s-work")

	r.setShips(needing("s-work", "work", "permission:Bash", "p-2"))
	var cards []needEntry
	waitFor(t, "a second card for the identical prompt", func() bool { cards = r.cardsFor("work", "s-work"); return len(cards) == 2 })
	if cards[0].ID != one.ID || cards[1].ID == one.ID || cards[1].Card.Item != "p-2" {
		t.Errorf("cards = %+v, want the first card kept and a new one for stop p-2", cards)
	}
	r.waitState("work", one.ID, "settled_terminal", "")

	r.restart()
	r.setShips(needing("s-work", "work", "permission:Bash", "p-2"), needing("s-home", "home", "stop", "t-1"))
	r.stopCardFor("home", "s-home")
	if n := len(r.logged("work")); n != 2 {
		t.Errorf("after a restart the work chat holds %d cards, want the same two", n)
	}
}

func TestAStopThatEndsWithNoRouteAnsweringItSettlesInTheTerminalOnce(t *testing.T) {
	r := newNeedRig(t)
	ask := needing("s-work", "work", "permission:Bash", "p-1")
	r.setShips(ask, needing("s-home", "home", "stop", "t-1"))
	r.start()
	pa := r.stopCardFor("work", "s-work")
	stop := r.stopCardFor("home", "s-home")

	// A permission denied at the terminal turns the prompt into a finished turn, with a new stop.
	r.setShips(needing("s-work", "work", "stop", "t-2"), resumed(needing("s-home", "home", "stop", "t-1")))
	r.waitState("work", pa.ID, "settled_terminal", "")
	r.waitState("home", stop.ID, "settled_terminal", "")
	waitFor(t, "a stop card for the turn the denied prompt became", func() bool { return len(r.cardsFor("work", "s-work")) == 2 })

	// A settled card never reopens, not for the same stop id and not after a restart.
	r.restart()
	r.setShips(ask, needing("s-home", "home", "stop", "t-3"))
	waitFor(t, "the home chat's new card", func() bool { return len(r.cardsFor("home", "s-home")) == 2 })
	if got := r.waitState("work", pa.ID, "settled_terminal", ""); got.Card.AnsweredIn != "" {
		t.Errorf("settled card = %+v, want no answered_in", got.Card)
	}
	if n := len(r.cardsFor("work", "s-work")); n != 2 {
		t.Errorf("the work ship has %d cards after its settled stop id came back, want the same two", n)
	}
}

func TestAStopAnsweredThroughAShipsRouteReadsAnsweredInTheInboxOrViaAdmiralBot(t *testing.T) {
	r := newNeedRig(t)
	a := needing("s-work", "work", "permission:Bash", "p-1")
	b := needing("s-home", "home", "stop", "t-1")
	r.setShips(a, b)
	r.start()
	ca := r.stopCardFor("work", "s-work")
	cb := r.stopCardFor("home", "s-home")

	byHand, byBot := resumed(a), resumed(b)
	byHand.StopAnswered = &ships.StopAnswered{StopID: "p-1"}
	byBot.StopAnswered = &ships.StopAnswered{StopID: "t-1", Via: "admiralbot"}
	r.setShips(byHand, byBot)
	r.waitState("work", ca.ID, "answered", "inbox")
	r.waitState("home", cb.ID, "answered", "admiralbot")
}

func TestAShipThatMoorsAnchorsOrLeavesTheListMovesOnItsOpenCards(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-moor", "work", "stop", "t-1"), needing("s-anchor", "work", "permission:Bash", "p-1"), needing("s-gone", "work", "stop", "t-2"))
	r.start()
	ids := map[string]string{}
	for _, n := range []string{"s-moor", "s-anchor", "s-gone"} {
		ids[n] = r.stopCardFor("work", n).ID
	}

	moored, anchored := needing("s-moor", "work", "", ""), needing("s-anchor", "work", "", "")
	moored.Status, anchored.Status = ships.StatusMoored, ships.StatusAnchored
	r.setShips(moored, anchored)
	for _, id := range ids {
		r.waitState("work", id, "moved_on", "")
	}
}

func TestTheStateOfACardSurvivesARestartOfTheServer(t *testing.T) {
	r := newNeedRig(t)
	a := needing("s-work", "work", "stop", "t-1")
	r.setShips(a)
	r.start()
	c := r.stopCardFor("work", "s-work")
	r.setShips(resumed(a))
	r.waitState("work", c.ID, "settled_terminal", "")

	r.restart()
	r.setShips(a)
	if got := r.waitState("work", c.ID, "settled_terminal", ""); got.Card.ItemKind != "stop" {
		t.Errorf("card after a restart = %+v, want it still settled", got.Card)
	}
}

func TestTappingAllowSendsTheChoiceBoundToTheStopAndTheCardReadsAnsweredInTheChat(t *testing.T) {
	r := newNeedRig(t)
	a := needing("s-work", "work", "permission:Bash", "p-1")
	r.setShips(a)
	r.start()
	c := r.stopCardFor("work", "s-work")

	// The ship leaves its prompt the instant the keys land, and the next pass may see that before the route returns.
	stop := make(chan struct{})
	var seen sync.Map
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			for _, e := range r.servedQuietly("work") {
				if e.ID == c.ID {
					seen.Store(e.Card.State+"/"+e.Card.AnsweredIn, true)
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	rec := r.post("work", c.ID, map[string]any{"choice": "allow"})
	if rec.Code != http.StatusOK {
		close(stop)
		wg.Wait()
		t.Fatalf("POST allow = %d %s, want 200", rec.Code, rec.Body)
	}
	r.setShips(resumed(a))
	r.waitState("work", c.ID, "answered", "chat")
	close(stop)
	wg.Wait()
	seen.Range(func(k, _ any) bool {
		if k != "open/" && k != "answered/chat" {
			t.Errorf("the card was served as %v while it was answered through the chat, want only open and answered/chat", k)
		}
		return true
	})
	want := []stopCall{{"s-work", ships.StopAnswer{StopID: "p-1", Reason: "permission:Bash", Choice: "allow"}}}
	if got := r.stopCalls(); !slices.Equal(got, want) {
		t.Errorf("stop answers = %+v, want %+v: the choice bound to the stop id and the reason the card was posted for", got, want)
	}
}

func TestDenyingThroughTheCardAnswersItInTheChatAndTheNextPromptGetsItsOwnCard(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-work", "work", "permission:Bash", "p-1"))
	r.start()
	c := r.stopCardFor("work", "s-work")

	if rec := r.post("work", c.ID, map[string]any{"choice": "deny"}); rec.Code != http.StatusOK {
		t.Fatalf("POST deny = %d %s, want 200", rec.Code, rec.Body)
	}
	// Deny leaves the pane at a finished turn with a new stop.
	r.setShips(needing("s-work", "work", "stop", "t-1"))
	r.waitState("work", c.ID, "answered", "chat")
	waitFor(t, "the card for the turn Deny leaves", func() bool { return len(r.cardsFor("work", "s-work")) == 2 })
	if got := r.stopCalls(); len(got) != 1 || got[0].Answer.Choice != "deny" {
		t.Errorf("stop answers = %+v, want one deny", got)
	}
}

func TestSendingTextOnAStopCardTypesItBoundToTheStop(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-work", "work", "stop", "t-1"))
	r.start()
	c := r.stopCardFor("work", "s-work")

	if rec := r.post("work", c.ID, map[string]any{"text": "now run the tests"}); rec.Code != http.StatusOK {
		t.Fatalf("POST text = %d %s, want 200", rec.Code, rec.Body)
	}
	want := []stopCall{{"s-work", ships.StopAnswer{StopID: "t-1", Reason: "stop", Text: "now run the tests"}}}
	if got := r.stopCalls(); !slices.Equal(got, want) {
		t.Errorf("stop answers = %+v, want %+v", got, want)
	}
}

func TestATapOnAStopTheShipHasLeftIsRefusedWithTheItemIsAnsweredMessage(t *testing.T) {
	for name, err := range map[string]error{"the pane moved on": ships.ErrStopMoved, "the ship is gone": ships.ErrNotFound} {
		t.Run(name, func(t *testing.T) {
			r := newNeedRig(t)
			r.setShips(needing("s-work", "work", "permission:Bash", "p-1"))
			r.start()
			c := r.stopCardFor("work", "s-work")
			r.failStops(err)

			rec := r.post("work", c.ID, map[string]any{"choice": "allow"})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "item p-1 is already answered") {
				t.Errorf("POST on a stale stop = %d %s, want 409 item p-1 is already answered", rec.Code, rec.Body)
			}
		})
	}
}

func TestAnAnswerTheStopCannotTakeIs400WithTheShipsReason(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-work", "work", "stop", "t-1"))
	r.start()
	c := r.stopCardFor("work", "s-work")
	r.failStops(&ships.StopRefused{Msg: "text cannot be typed into the pane"})

	rec := r.post("work", c.ID, map[string]any{"text": "bad"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "text cannot be typed into the pane") {
		t.Errorf("POST refused by the ship = %d %s, want 400 with the ship's message", rec.Code, rec.Body)
	}
	r.failStops(errors.New("tmux is gone"))
	if rec := r.post("work", c.ID, map[string]any{"text": "again"}); rec.Code != http.StatusInternalServerError {
		t.Errorf("POST failing inside the ship = %d %s, want 500", rec.Code, rec.Body)
	}
}

func TestATapOnASettledCardIsRefusedAndSendsNothing(t *testing.T) {
	r := newNeedRig(t)
	a := needing("s-work", "work", "permission:Bash", "p-1")
	r.setShips(a)
	r.start()
	c := r.stopCardFor("work", "s-work")
	r.setShips(resumed(a))
	r.waitState("work", c.ID, "settled_terminal", "")

	rec := r.post("work", c.ID, map[string]any{"choice": "allow"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "item p-1 is already answered") {
		t.Errorf("POST on a settled card = %d %s, want 409 item p-1 is already answered", rec.Code, rec.Body)
	}
	holdCards(t, 300*time.Millisecond, func() string {
		if got := r.stopCalls(); len(got) != 0 {
			return fmt.Sprintf("the ship was asked %+v for a card already settled, want nothing", got)
		}
		return ""
	})
}

func TestABodyThatDoesNotFitTheCardIsRefusedAndSendsNothing(t *testing.T) {
	r := newNeedRig(t)
	r.setShips(needing("s-perm", "work", "permission:Bash", "p-1"), needing("s-stop", "work", "stop", "t-1"),
		needing("s-menu", "work", "permission:ExitPlanMode", "m-1"), needing("s-new", "work", "not_started", "n-1"))
	r.start()
	perm, stop, menu, fresh := r.stopCardFor("work", "s-perm"), r.stopCardFor("work", "s-stop"), r.stopCardFor("work", "s-menu"), r.stopCardFor("work", "s-new")

	for name, c := range map[string]struct {
		card string
		body map[string]any
	}{
		"text on a permission card":       {perm.ID, map[string]any{"text": "hi"}},
		"an unknown choice":               {perm.ID, map[string]any{"choice": "maybe"}},
		"a choice on a stop card":         {stop.ID, map[string]any{"choice": "allow"}},
		"an empty text on a stop card":    {stop.ID, map[string]any{"text": " "}},
		"a choice on a card with no keys": {menu.ID, map[string]any{"choice": "allow"}},
		"anything on a not-started card":  {fresh.ID, map[string]any{"text": "hi"}},
	} {
		if rec := r.post("work", c.card, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	holdCards(t, 300*time.Millisecond, func() string {
		if got := r.stopCalls(); len(got) != 0 {
			return fmt.Sprintf("the ship was asked %+v for bodies that do not fit their card, want nothing", got)
		}
		return ""
	})
}

func TestAMarkOnAStopThatStillStandsSettlesNothingAndTheEndOfTheStopSettlesItAnswered(t *testing.T) {
	r := newNeedRig(t)
	a := needing("s-work", "work", "stop", "t-1")
	r.setShips(a)
	r.start()
	c := r.stopCardFor("work", "s-work")

	// An Escape at an idle prompt marks the stop but ends nothing.
	marked := a
	marked.StopAnswered = &ships.StopAnswered{StopID: "t-1"}
	r.setShips(marked)
	holdCards(t, 300*time.Millisecond, func() string {
		for _, e := range r.served("work") {
			if e.ID == c.ID && e.Card.State != "open" {
				return "the card reads " + e.Card.State + " while the stop still stands"
			}
		}
		return ""
	})

	done := resumed(a)
	done.StopAnswered = marked.StopAnswered
	r.setShips(done)
	r.waitState("work", c.ID, "answered", "inbox")
}

const atticStation = "33333333333333333333333333333333"

// farBook is the paired stations the rig lists and the crossed answers it was asked for.
type farBook struct {
	mu      sync.Mutex
	list    []CrossedStation
	calls   []farCall
	err     error
	entered chan struct{} // with hold, one send per answer it is holding
	hold    chan struct{}
}

type farCall struct {
	Station, Session string
	Answer           ships.StopAnswer
}

type farRig struct {
	*needRig
	far    *farBook
	passes int
}

// newFarRig is the launching station: fleet work launched the crossed ships, which run on another station in a fleet called home.
func newFarRig(t *testing.T) *farRig {
	t.Helper()
	r := &farRig{needRig: newNeedRig(t), far: &farBook{}}
	far := r.far
	r.chat = func(s *Service) {
		s.StationID = hereStation
		s.CrossedStations = func() []CrossedStation {
			far.mu.Lock()
			defer far.mu.Unlock()
			return slices.Clone(far.list)
		}
		s.AnswerCrossedStop = func(_ context.Context, station, session string, a ships.StopAnswer) error {
			far.mu.Lock()
			far.calls = append(far.calls, farCall{station, session, a})
			err, entered, hold := far.err, far.entered, far.hold
			far.mu.Unlock()
			if hold != nil {
				entered <- struct{}{}
				<-hold
			}
			return err
		}
	}
	return r
}

func (r *farRig) setStations(list ...CrossedStation) {
	r.far.mu.Lock()
	r.far.list = list
	r.far.mu.Unlock()
	if r.svc != nil {
		r.svc.ShipsChanged()
	}
}

func (r *farRig) fail(err error) {
	r.far.mu.Lock()
	defer r.far.mu.Unlock()
	r.far.err = err
}

func (r *farRig) farCalls() []farCall {
	r.far.mu.Lock()
	defer r.far.mu.Unlock()
	return slices.Clone(r.far.calls)
}

// passed returns once a whole pass has run over what the rig lists now: two local stops in turn, each waited for.
func (r *farRig) passed() {
	r.t.Helper()
	for range 2 {
		r.passes++
		name := fmt.Sprintf("sentinel-%d", r.passes)
		r.stops.mu.Lock()
		list := append(slices.Clone(r.stops.list), needing(name, "home", "stop", name))
		r.stops.mu.Unlock()
		r.setShips(list...)
		r.stopCardFor("home", name)
	}
}

// far is a ship that fleet work here launched and the other station runs, waiting on the stop.
func farNeed(name, reason, stopID string) ships.Ship {
	s := needing(name, "home", reason, stopID)
	s.Station = thereStation
	return crossed(s, hereStation, "work")
}

func studio(list ...ships.Ship) CrossedStation {
	return CrossedStation{ID: thereStation, Name: "Studio", Whole: true, Ships: list}
}

// notWhole is the station while it is offline or has not listed everything.
func notWhole(list ...ships.Ship) CrossedStation {
	s := studio(list...)
	s.Whole = false
	return s
}

func TestACrossedShipThatStoppedPostsOneCardInItsLaunchingFleetNamingItsStation(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	unstarted := farNeed("far-new", "not_started", "")
	list := studio(farNeed("far-ask", "permission:Bash", "p-1"), farNeed("far-done", "stop", "t-1"), unstarted, farNeed("far-blank", "permission:Bash", ""))
	r.setStations(list)
	r.setShips(needing("s-work", "work", "stop", "t-near"))
	r.start()

	for name, want := range map[string]needCard{
		"far-ask":  {ItemKind: "permission", Item: "p-1", Tool: "Bash", Answerable: true},
		"far-done": {ItemKind: "stop", Item: "t-1", Answerable: true},
		"far-new":  {ItemKind: "not_started", Item: unstarted.Launched},
	} {
		got := r.stopCardFor("work", name).Card
		if got.ItemKind != want.ItemKind || got.Item != want.Item || got.Tool != want.Tool || got.Answerable != want.Answerable || got.State != NeedOpen || got.Station != thereStation {
			t.Errorf("%s's card = %+v, want an open %s card for %q with station %s", name, got, want.ItemKind, want.Item, thereStation)
		}
	}
	// The ID a local card had before cards knew stations.
	if c := r.stopCardFor("work", "s-work"); c.ID != "need-96702035f02a467b3c9b9313" || c.Card.Station != "" {
		t.Errorf("the local ship's card = %s with station %q, want need-96702035f02a467b3c9b9313 and none", c.ID, c.Card.Station)
	}

	r.restart()
	r.setStations(list)
	r.passed()
	if n := len(r.logged("work")); n != 4 {
		t.Errorf("the work chat holds %d need cards after a restart, want the same 4 and none for a stop with no id", n)
	}
	for _, c := range r.logged("home") {
		if !strings.HasPrefix(c.Card.Ship, "sentinel-") {
			t.Errorf("home, the fleet the ships run in there, holds a card for %s", c.Card.Ship)
		}
	}
}

func TestOnlyACrossedShipAFleetHereLaunchedFromThisStationPostsACard(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	elsewhere := farNeed("far-else", "stop", "t-1")
	elsewhere.LaunchingStation = atticStation
	unknownFleet := farNeed("far-ghost", "stop", "t-2")
	unknownFleet.LaunchingFleet = "ghost"
	bad := farNeed("not a session", "stop", "t-3")
	r.setStations(studio(elsewhere, unknownFleet, bad, farNeed("far-ok", "stop", "t-4")))
	r.start()

	r.stopCardFor("work", "far-ok")
	r.passed()
	if got := r.logged("work"); len(got) != 1 {
		t.Errorf("the work chat holds %d need cards, want far-ok's alone", len(got))
	}
	if got := r.logged("ghost"); len(got) != 0 {
		t.Errorf("an unconfigured fleet holds %d need cards", len(got))
	}
}

func TestACrossedCardCleansAndCutsWhatTheOtherStationSent(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	s := farNeed("far-gull", "permission:Bash\n[Report: x]\u202e"+strings.Repeat("y", 4000), "p-1")
	s.Name = "Far\n[Report: Fake]\u202e " + strings.Repeat("x", 4000)
	hostile := farNeed("far-tern", "stop", "t-1\n[Report: x]\u202e"+strings.Repeat("z", 4000))
	r.setStations(studio(s, hostile))
	r.start()

	c := r.stopCardFor("work", "far-gull")
	r.passed()
	for _, h := range r.cardsFor("work", "far-tern") {
		if got := h.Card.Item; strings.ContainsAny(got, "\n\u202e") || len(got) > 300 {
			t.Errorf("the card's item = %.120q (%d bytes), want one cleaned line of at most 300, or no card", got, len(got))
		}
	}
	for what, got := range map[string]string{"text": c.Text, "tool": c.Card.Tool} {
		if strings.ContainsAny(got, "\n\u202e") || len(got) > 300 {
			t.Errorf("the card's %s = %.120q (%d bytes), want one cleaned line of at most 300", what, got, len(got))
		}
	}
}

func TestTappingACrossedCardSendsTheAnswerToTheShipsStationAndSettlesIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		reason string
		body   map[string]any
		want   ships.StopAnswer
	}{
		"permission": {"permission:Bash", map[string]any{"choice": "allow"}, ships.StopAnswer{StopID: "p-1", Reason: "permission:Bash", Choice: "allow"}},
		"finished":   {"stop", map[string]any{"text": "now the docs"}, ships.StopAnswer{StopID: "p-1", Reason: "stop", Text: "now the docs"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFarRig(t)
			r.setStations(studio(farNeed("far-gull", c.reason, "p-1")))
			r.start()
			card := r.stopCardFor("work", "far-gull")

			rec := r.post("work", card.ID, c.body)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"answered":"p-1"`) {
				t.Fatalf("answer = %d %s, want 200 answered p-1", rec.Code, rec.Body)
			}
			if got, want := r.farCalls(), []farCall{{thereStation, "far-gull", c.want}}; !slices.Equal(got, want) {
				t.Errorf("sent to the other station %+v, want %+v", got, want)
			}
			if got := r.stopCalls(); len(got) != 0 {
				t.Errorf("this station's ships were answered too: %+v", got)
			}
			r.waitState("work", card.ID, "answered", "chat")
		})
	}
}

func TestACrossedAnswerThatFailsLeavesTheCardOpenAndIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err    error
		status int // 0 for any refusal
		says   string
	}{
		"offline":    {errors.New("Studio is offline"), 0, "Studio is offline"},
		"not whole":  {errors.New("Studio has not listed all its ships yet"), http.StatusBadGateway, "Studio has not listed"},
		"timeout":    {errors.New("Studio did not answer in time"), 0, "Studio did not answer in time"},
		"refusal":    {&ships.StopRefused{Msg: "Studio: that prompt is answered in the terminal"}, 0, "Studio: that prompt is answered in the terminal"},
		"stop moved": {ships.ErrStopMoved, http.StatusConflict, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFarRig(t)
			r.setStations(studio(farNeed("far-gull", "stop", "t-1")))
			r.start()
			card := r.stopCardFor("work", "far-gull")
			r.fail(c.err)

			rec := r.post("work", card.ID, map[string]any{"text": "go"})
			if rec.Code < 400 || c.status != 0 && rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
				t.Errorf("answer = %d %s, want a refusal (status %d) saying %q", rec.Code, rec.Body, c.status, c.says)
			}
			r.passed()
			if got := r.waitState("work", card.ID, NeedOpen, ""); got.Card.AnsweredIn != "" {
				t.Errorf("card = %+v, want it still open", got.Card)
			}
			if n := len(r.farCalls()); n != 1 {
				t.Errorf("the answer was sent %d times, want once", n)
			}

			r.fail(nil)
			if rec := r.post("work", card.ID, map[string]any{"text": "go"}); rec.Code != http.StatusOK {
				t.Errorf("a second tap after the failure = %d %s, want 200", rec.Code, rec.Body)
			}
		})
	}
}

func TestACrossedShipAndALocalShipOfOneSessionKeepSeparateCards(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	near, away := needing("twin", "work", "stop", "t-1"), farNeed("twin", "stop", "t-1")
	r.far.entered, r.far.hold = make(chan struct{}, 1), make(chan struct{})
	r.setStations(studio(away))
	r.setShips(near)
	r.start()

	var nearID, farID string
	waitFor(t, "a card for each of the two ships", func() bool {
		for _, c := range r.cardsFor("work", "twin") {
			if c.Card.Station == "" {
				nearID = c.ID
			} else {
				farID = c.ID
			}
		}
		return nearID != "" && farID != ""
	})
	if nearID == farID {
		t.Fatalf("both ships' cards have the id %s", nearID)
	}

	tapped := make(chan *httptest.ResponseRecorder, 1)
	release := sync.OnceFunc(func() { close(r.far.hold) })
	t.Cleanup(release)
	go func() { tapped <- r.post("work", farID, map[string]any{"text": "go"}) }()
	select {
	case <-r.far.entered:
	case rec := <-tapped:
		t.Fatalf("the crossed tap was refused before it was sent: %d %s", rec.Code, rec.Body)
	}

	r.setShips(resumed(near))
	r.waitState("work", nearID, "settled_terminal", "")
	r.waitState("work", farID, NeedOpen, "")

	release()
	if rec := <-tapped; rec.Code != http.StatusOK {
		t.Fatalf("the crossed tap = %d %s, want 200", rec.Code, rec.Body)
	}
	r.waitState("work", farID, "answered", "chat")
	r.waitState("work", nearID, "settled_terminal", "")
}

func TestALocalShipLeavingSettlesItsCardAndNotTheCrossedShipOfTheSameSession(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	r.setStations(studio(farNeed("twin", "stop", "t-1")))
	r.setShips(needing("twin", "work", "stop", "t-1"))
	r.start()
	var cards []needEntry
	waitFor(t, "a card for each of the two ships", func() bool { cards = r.cardsFor("work", "twin"); return len(cards) == 2 })

	r.setShips()
	r.passed()
	for _, c := range r.cardsFor("work", "twin") {
		want := NeedMovedOn
		if c.Card.Station == thereStation {
			want = NeedOpen
		}
		if c.Card.State != want {
			t.Errorf("the card with station %q is %s, want %s", c.Card.Station, c.Card.State, want)
		}
	}
}

func TestNothingIsPostedOrSettledWhileTheShipsStationIsNotWhole(t *testing.T) {
	t.Parallel()
	for name, away := range map[string]CrossedStation{
		"listing nothing":  notWhole(),
		"listing new stop": notWhole(farNeed("far-gull", "stop", "t-2")),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFarRig(t)
			r.setStations(studio(farNeed("far-gull", "stop", "t-1")))
			r.start()
			first := r.stopCardFor("work", "far-gull")

			r.setStations(away)
			r.passed()
			r.restart()
			r.passed()
			if got := r.cardsFor("work", "far-gull"); len(got) != 1 || got[0].Card.State != NeedOpen {
				t.Fatalf("while the station is away, cards = %+v, want the first alone, still open", got)
			}

			r.setStations(studio(farNeed("far-gull", "stop", "t-2")))
			r.waitState("work", first.ID, "settled_terminal", "")
			r.passed()
			if got := r.cardsFor("work", "far-gull"); len(got) != 2 || got[1].Card.Item != "t-2" || got[1].Card.State != NeedOpen {
				t.Errorf("after the return, cards = %+v, want a second, open one for stop t-2, posted once", got)
			}
		})
	}
}

func TestACrossedCardSettlesByWhatItsStationListsNext(t *testing.T) {
	t.Parallel()
	ask := func() ships.Ship { return farNeed("far-gull", "stop", "t-1") }
	answeredAs := func(stopID, via string) CrossedStation {
		s := resumed(ask())
		s.StopAnswered = &ships.StopAnswered{StopID: stopID, Via: via}
		return studio(s)
	}
	moored := resumed(ask())
	moored.Status = ships.StatusMoored
	for name, c := range map[string]struct {
		next      []CrossedStation
		state, in string
	}{
		"answered there":         {[]CrossedStation{answeredAs("t-1", "")}, NeedAnswered, AnsweredInbox},
		"answered by AdmiralBot": {[]CrossedStation{answeredAs("t-1", "admiralbot")}, NeedAnswered, AnsweredAdmiralBot},
		"another stop answered":  {[]CrossedStation{answeredAs("t-0", "")}, NeedSettledTerminal, ""},
		"back at work":           {[]CrossedStation{studio(resumed(ask()))}, NeedSettledTerminal, ""},
		"moored":                 {[]CrossedStation{studio(moored)}, NeedMovedOn, ""},
		"not listed":             {[]CrossedStation{studio()}, NeedMovedOn, ""},
		"station unpaired":       {nil, NeedMovedOn, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFarRig(t)
			r.setStations(studio(ask()))
			r.start()
			card := r.stopCardFor("work", "far-gull")
			r.setStations(c.next...)
			r.waitState("work", card.ID, c.state, c.in)
		})
	}
}

// postFrom answers a card as the paired station from, or as a browser when from is "".
func (r *needRig) postFrom(from, fleet, card string, body any) *httptest.ResponseRecorder {
	r.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/chat/"+fleet+"/need-cards/"+card+"/answer", strings.NewReader(string(b)))
	if from != "" {
		req.Header.Set("X-Test-Station", from)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

func TestACrossedCardTakesAnAnswerOnlyFromTheShipsOwnStationOrABrowser(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		from   string
		status int
	}{
		"browser":            {"", http.StatusOK},
		"the ship's station": {thereStation, http.StatusOK},
		"a third station":    {"third-station", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFarRig(t)
			r.setStations(studio(farNeed("far-gull", "stop", "t-1")))
			r.start()
			r.svc.StationOf = func(req *http.Request) string { return req.Header.Get("X-Test-Station") }
			card := r.stopCardFor("work", "far-gull")

			rec := r.postFrom(c.from, "work", card.ID, map[string]any{"text": "go"})
			if rec.Code != c.status {
				t.Fatalf("answer = %d %s, want %d", rec.Code, rec.Body, c.status)
			}
			if c.status != http.StatusForbidden {
				if n := len(r.farCalls()); n != 1 {
					t.Errorf("the answer was sent %d times, want once", n)
				}
				return
			}
			if says := rec.Body.String(); !strings.Contains(says, "the ship's own station or on this one") {
				t.Errorf("refusal = %s, want it to say where to answer", says)
			}
			if got := r.farCalls(); len(got) != 0 {
				t.Errorf("sent %+v, want nothing", got)
			}
			r.waitState("work", card.ID, NeedOpen, "")
		})
	}
}

// A local card's answer has always come from wherever the fleet's chat is open.
func TestALocalCardStillTakesAnAnswerFromAPairedStation(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	r.setShips(needing("near-gull", "work", "stop", "t-1"))
	r.start()
	r.svc.StationOf = func(req *http.Request) string { return req.Header.Get("X-Test-Station") }
	card := r.stopCardFor("work", "near-gull")

	if rec := r.postFrom("third-station", "work", card.ID, map[string]any{"text": "go"}); rec.Code != http.StatusOK {
		t.Errorf("answer = %d %s, want 200", rec.Code, rec.Body)
	}
}
