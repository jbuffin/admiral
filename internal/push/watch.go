package push

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

// NotStartedPushWait is how long past launch a session must be not started before it pushes; the inbox shows it sooner.
const NotStartedPushWait = 30 * time.Second

// Decided is an event with what Decide made of it. For a Clear, Event is the event that pushed.
type Decided struct {
	Event   Event
	Outcome Outcome
}

// Sink receives each event that Decide did not drop, and a Clear when a key that pushed stops needing the engineer.
// It must not block.
type Sink interface {
	Deliver(Decided)
}

// Recorder is a Sink that keeps what it was given.
type Recorder struct {
	mu     sync.Mutex
	events []Decided
}

func (r *Recorder) Deliver(d Decided) {
	r.mu.Lock()
	r.events = append(r.events, d)
	r.mu.Unlock()
}

func (r *Recorder) Events() []Decided {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Decided(nil), r.events...)
}

// Watcher turns ship and Inbox snapshots into events, once per new occurrence. The first snapshot of each kind is
// what already waits at startup: seen, not new.
type Watcher struct {
	watching func() bool
	notify   func(fleet string) bool
	sinks    []Sink
	now      func() time.Time
	cards    Cards
	told     Announcements

	mu         sync.Mutex
	shipsSeen  bool
	asking     map[string]bool   // ship or crew boat -> waiting on a question or approval
	askedCard  map[string]string // asking ship -> the card its stop posts, so a new stop pushes again
	announced  map[string]string // ship or crew boat -> the terminal prompt last announced
	anchored   map[string]bool
	ready      map[string]bool
	polled     map[string]bool // moored ship -> its PRs have been polled since Admiral started
	mooredAt0  map[string]bool // ships already moored in the first snapshot
	fleetOf    map[string]ships.Ship
	waiting    bool // a not-started session is still inside NotStartedPushWait
	inboxSeen  bool
	inboxItems map[string]bool
	// pushedShips and pushedInbox hold the event behind each key whose last decided outcome was Push, per snapshot
	// that detects it; events from Emit are in neither, so they never clear.
	pushedShips, pushedInbox map[string]Event
	// Late says, once, that a session was already there when its server was first read late, so it is not news. Nil
	// means none is. Set before the first Ships.
	Late func(session string) bool
	// lastShips and lastItems are the lists last processed, for the sinks that follow the count.
	lastShips []ships.Ship
	lastItems []inbox.Item
}

// snapshot tells the sinks that follow the count which lists have been processed; called with w.mu released.
func (w *Watcher) snapshot(shipList []ships.Ship, items []inbox.Item, ok bool) {
	if !ok {
		return
	}
	for _, s := range w.sinks {
		if sn, is := s.(Snapshotter); is {
			func() {
				defer recoverSink()
				sn.Snapshot(shipList, items)
			}()
		}
	}
}

// settle runs after a snapshot's clears and events, so a count change that a push carried is not sent again.
func (w *Watcher) settle(ok bool) {
	if !ok {
		return
	}
	for _, s := range w.sinks {
		if sn, is := s.(Snapshotter); is {
			func() {
				defer recoverSink()
				sn.Settle()
			}()
		}
	}
}

func recoverSink() {
	if r := recover(); r != nil {
		log.Printf("push: a sink panicked: %v", r)
	}
}

// takeCleared removes and returns the pushed events whose key is not in live. It is called with w.mu held.
func takeCleared(pushed map[string]Event, live map[string]bool) []Event {
	var out []Event
	for key, ev := range pushed {
		if !live[key] {
			out = append(out, ev)
			delete(pushed, key)
		}
	}
	return out
}

func (w *Watcher) sendClears(evs []Event) {
	for _, ev := range evs {
		for _, s := range w.sinks {
			deliver(s, Decided{ev, Clear})
		}
	}
}

func NewWatcher(watching func() bool, notify func(fleet string) bool, sinks ...Sink) *Watcher {
	return &Watcher{watching: watching, notify: notify, sinks: sinks, now: time.Now}
}

// Cards says which need card a ship or an Inbox item has and its choices; needcard.Resolver is one.
type Cards interface {
	ForShip(ships.Ship) (string, []needcard.Choice)
	ForItem(inbox.Item) (string, []needcard.Choice)
}

// WithCards gives the Watcher the cards its events name.
func (w *Watcher) WithCards(c Cards) *Watcher {
	w.cards = c
	return w
}

// Announcements remembers, past a restart, the terminal prompt each ship or boat last announced.
type Announcements interface {
	Announced(session, crew, stop string) bool
	Announce(session, crew, stop string)
}

// WithAnnouncements has a terminal prompt that opened while Admiral was down alert once.
func (w *Watcher) WithAnnouncements(a Announcements) *Watcher {
	w.told, w.announced = a, map[string]string{}
	return w
}

// WithClock replaces the clock NotStartedPushWait is measured on.
func (w *Watcher) WithClock(now func() time.Time) *Watcher {
	w.now = now
	return w
}

// Waiting is whether a not-started session has yet to reach NotStartedPushWait, so its push needs another look with no event.
func (w *Watcher) Waiting() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waiting
}

// early is whether a not-started session is still inside NotStartedPushWait.
func (w *Watcher) early(reason, launched string) bool {
	t, err := time.Parse(time.RFC3339, launched)
	return reason == "not_started" && err == nil && w.now().Sub(t) < NotStartedPushWait
}

// Emit is the way in for events that no detector produces yet.
func (w *Watcher) Emit(ev Event) { w.emit(ev, nil) }

// emit decides ev and, when it pushes and a snapshot owns it, remembers it in that snapshot's pushed set.
func (w *Watcher) emit(ev Event, owner *map[string]Event) {
	notify := true
	if ev.Fleet != "" {
		notify = w.notify(ev.Fleet)
	}
	out := Decide(ev, w.watching(), notify)
	if out == Nothing {
		return
	}
	if out == Push && owner != nil {
		w.mu.Lock()
		if *owner == nil {
			*owner = map[string]Event{}
		}
		(*owner)[ev.Key] = ev
		w.mu.Unlock()
	}
	for _, s := range w.sinks {
		deliver(s, Decided{ev, out})
	}
}

// deliver keeps a panicking sink from taking the feed, and so Admiral, down with it.
func deliver(s Sink, d Decided) {
	defer recoverSink()
	s.Deliver(d)
}

// asks is whether a needs-you reason is a question or an approval, as the hooks and the bell write it.
// A finished turn (stop), idle, unknown and the ship-level crew reason are only counted.
func asks(reason string) bool {
	switch {
	case reason == "question", reason == "permission", reason == "bell", reason == "not_started",
		strings.HasPrefix(reason, "permission:"),
		reason == "notification:permission_prompt", reason == "notification:elicitation_dialog", reason == "notification:terminal_wait":
		return true
	}
	return false
}

func askText(reason string) string {
	if strings.HasPrefix(reason, "permission") || strings.HasSuffix(reason, "permission_prompt") {
		return "needs your approval"
	}
	if reason == "not_started" {
		return "needs you to finish starting"
	}
	if reason == "bell" {
		return "needs you"
	}
	return "has a question"
}

// terminalText never calls a prompt a question: a permission can be in front of one, where Enter approves it.
func terminalText(t *ships.TerminalWait) string {
	if t.Uncertain {
		return "may be waiting in its terminal"
	}
	if t.Permission {
		return "needs your approval in its terminal"
	}
	return "is waiting in its terminal"
}

func (w *Watcher) Ships(list []ships.Ship) {
	asking, anchored, ready, polled := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	askedCard := map[string]string{}
	fleetOf := make(map[string]ships.Ship, len(list))
	var events []Event
	waiting := false
	w.mu.Lock()
	first := !w.shipsSeen
	if first {
		w.mooredAt0 = map[string]bool{}
		for _, sh := range list {
			if sh.Status == ships.StatusMoored {
				w.mooredAt0[sh.Session] = true
			}
		}
	}
	late := false
	// A terminal prompt is news until it has been announced, however long it has waited.
	terminal := func(key string, ev Event, stop string) {
		asking[key] = true
		if stop != "" && w.announced[key] != stop {
			w.announced[key], ev.stop = stop, stop
			events = append(events, ev)
		}
	}
	note := func(seen map[string]bool, now map[string]bool, key string, ev Event) {
		now[key] = true
		if !first && !late && !seen[key] {
			events = append(events, ev)
		}
	}
	for _, sh := range list {
		fleetOf[sh.Session] = sh
		late = w.Late != nil && w.Late(sh.Session)
		base := Event{Fleet: sh.Fleet, FleetName: sh.FleetName, Name: sh.Name, Target: TargetPeek, Session: sh.Session}
		switch {
		case sh.Status == ships.StatusNeedsYou && asks(sh.Reason) && w.early(sh.Reason, sh.Launched):
			waiting = true
		case sh.Status == ships.StatusNeedsYou && asks(sh.Reason):
			ev := base
			ev.Kind, ev.Key, ev.Text = ShipQuestion, sh.Session, askText(sh.Reason)
			if w.cards != nil {
				ev.Card, ev.Choices = w.cards.ForShip(sh)
			}
			id := ev.Card
			if sh.Terminal != nil {
				ev.Text, ev.Target, id = terminalText(sh.Terminal), TargetTerminal, sh.StopID
			}
			askedCard[sh.Session] = id
			if sh.Terminal != nil && w.told != nil {
				terminal(sh.Session, ev, sh.StopID)
				break
			}
			// A new stop under the same tag replaces the earlier notification, which names a card that is gone.
			if prev, was := w.askedCard[sh.Session]; was && prev != id && !first {
				asking[sh.Session] = true
				events = append(events, ev)
			} else {
				note(w.asking, asking, sh.Session, ev)
			}
		case sh.Status == ships.StatusAnchored:
			ev := base
			ev.Kind, ev.Key, ev.Text, ev.Target = Anchored, sh.Session+":anchored", "stopped with an error", TargetShip
			note(w.anchored, anchored, sh.Session, ev)
		case sh.Status == ships.StatusMoored && sh.PolledAt != "":
			// Until a poll has answered, StackReady is false whatever the PRs say, so for a ship already moored at
			// startup the first answer only seeds; a ship that moors later is new.
			polled[sh.Session] = true
			if sh.StackReady && !sh.ReadySeen {
				ev := base
				ev.Kind, ev.Key, ev.Text, ev.Merge = ReadyToMerge, sh.Session+":ready", "is ready to merge", true
				ready[sh.Session] = true
				if !first && !w.ready[sh.Session] && (w.polled[sh.Session] || !w.mooredAt0[sh.Session]) {
					events = append(events, ev)
				}
			}
		}
		for _, b := range sh.Crew {
			if b.Status != sessionhost.CrewNeedsYou || !asks(b.Reason) {
				continue
			}
			if w.early(b.Reason, b.Launched) {
				waiting = true
				continue
			}
			ev := base
			ev.Kind, ev.Key, ev.Text, ev.Crew = ShipQuestion, sh.Session+"/"+b.Name, b.Name+" "+askText(b.Reason), b.Name
			key := sh.Session + "/" + b.Name
			if b.Terminal == nil {
				note(w.asking, asking, key, ev)
				continue
			}
			ev.Text, ev.Target = b.Name+" "+terminalText(b.Terminal), TargetTerminal
			if w.told != nil {
				terminal(key, ev, b.StopID)
				continue
			}
			askedCard[key] = b.StopID
			// The stop id comes with the first transcript read, so an empty one is no earlier prompt.
			if prev := w.askedCard[key]; prev != "" && prev != b.StopID && b.StopID != "" && !first {
				asking[key] = true
				events = append(events, ev)
			} else {
				note(w.asking, asking, key, ev)
			}
		}
	}
	w.askedCard = askedCard
	w.shipsSeen, w.asking, w.anchored, w.ready, w.polled, w.fleetOf, w.waiting = true, asking, anchored, ready, polled, fleetOf, waiting
	live := map[string]bool{}
	for k := range asking {
		live[k] = true
	}
	for k := range anchored {
		live[k+":anchored"] = true
	}
	for k := range ready {
		live[k+":ready"] = true
	}
	cleared := takeCleared(w.pushedShips, live)
	// A stop the engineer has seen stays in the Inbox and the count, but its notification is done.
	for _, sh := range list {
		if ev, ok := w.pushedShips[sh.Session]; ok && sh.Status == ships.StatusNeedsYou && sh.Seen {
			cleared = append(cleared, ev)
			delete(w.pushedShips, sh.Session)
		}
	}
	w.lastShips = list
	both := w.inboxSeen
	items := w.lastItems
	w.mu.Unlock()
	w.snapshot(list, items, both)
	w.sendClears(cleared)
	for _, ev := range events {
		if ev.stop == "" {
			w.emit(ev, &w.pushedShips)
		} else if !w.told.Announced(ev.Session, ev.Crew, ev.stop) {
			w.emit(ev, &w.pushedShips)
			w.told.Announce(ev.Session, ev.Crew, ev.stop)
		}
	}
	w.settle(both)
}

func (w *Watcher) Inbox(items []inbox.Item) {
	seen := make(map[string]bool, len(items))
	var events []Event
	w.mu.Lock()
	first := !w.inboxSeen
	for _, it := range items {
		key := it.Session + "/" + it.ID
		seen[key] = true
		if first || w.inboxItems[key] {
			continue
		}
		if ev, ok := w.itemEvent(it, key); ok {
			events = append(events, ev)
		}
	}
	w.inboxSeen, w.inboxItems = true, seen
	cleared := takeCleared(w.pushedInbox, seen)
	w.lastItems = items
	both := w.shipsSeen
	shipList := w.lastShips
	w.mu.Unlock()
	w.snapshot(shipList, items, both)
	w.sendClears(cleared)
	for _, ev := range events {
		w.emit(ev, &w.pushedInbox)
	}
	w.settle(both)
}

// itemEvent is called with w.mu held.
func (w *Watcher) itemEvent(it inbox.Item, key string) (Event, bool) {
	var kind Kind
	switch it.Kind {
	case inbox.KindQuestion:
		kind = InboxQuestion
		if _, chat := sessionhost.ChatFleetOfSession(it.Session); chat {
			kind = ChatQuestion
		}
	case inbox.KindWakeProposal:
		kind = WakeProposal
		// The item sits in the Admiral session with no fleet, so its fleet is the proposal's ship's.
		if p, ok := it.WakeProposal(); ok {
			if sh, known := w.fleetOf[p.Session]; known {
				it.Fleet, it.FleetName = sh.Fleet, sh.FleetName
			}
		}
	case inbox.KindFindings:
		kind = Findings
	default:
		return Event{}, false
	}
	var title string
	_ = json.Unmarshal(it.Field("title"), &title)
	name := it.Name
	if name == "" {
		name = it.FleetName
	}
	if name == "" {
		name = "Admiral"
	}
	ev := Event{Kind: kind, Fleet: it.Fleet, FleetName: it.FleetName, Key: key, Name: name, Text: title, Target: TargetPeek, Session: it.Session, Item: it.ID}
	if w.cards != nil {
		ev.Card, ev.Choices = w.cards.ForItem(it)
	}
	return ev, true
}

// Feed runs a Watcher on change signals: the signals never block, and a burst of them is read once.
type Feed struct {
	Watcher *Watcher
	Ships   func() []ships.Ship
	Items   func() []inbox.Item
	// InboxReady is whether the inbox has done its first scan; a change before that is not read.
	InboxReady func() bool
	// ShipsReady is whether the ship list can be trusted; a list read while tmux is unknown or lost says nothing about
	// which ships left, so it is neither read nor cleared on. Nil means always ready.
	ShipsReady func() bool
	// Recheck is how often a session still inside NotStartedPushWait is looked at again; a second when zero.
	Recheck time.Duration

	ship, item chan struct{}
	once       sync.Once
}

func (f *Feed) init() {
	f.once.Do(func() { f.ship, f.item = make(chan struct{}, 1), make(chan struct{}, 1) })
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// ShipsChanged and InboxChanged are the OnChange hooks. The Inbox list is first read only once the inbox has
// scanned, so a chat question that lands first cannot make everything already waiting look new.
func (f *Feed) ShipsChanged() { f.init(); poke(f.ship) }
func (f *Feed) InboxChanged() { f.init(); poke(f.item) }

func (f *Feed) shipsReady() bool { return f.ShipsReady == nil || f.ShipsReady() }

func (f *Feed) Run(ctx context.Context) {
	f.init()
	// A not-started session's push comes due with no event to announce it.
	every := f.Recheck
	if every <= 0 {
		every = time.Second
	}
	recheck := time.NewTicker(every)
	defer recheck.Stop()
	for {
		select {
		case <-recheck.C:
			if f.Watcher.Waiting() && f.shipsReady() {
				f.Watcher.Ships(f.Ships())
			}
		case <-f.ship:
			if !f.shipsReady() {
				continue
			}
			f.Watcher.Ships(f.Ships())
		case <-f.item:
			if f.InboxReady != nil && !f.InboxReady() {
				continue
			}
			f.Watcher.Inbox(f.Items())
		case <-ctx.Done():
			return
		}
	}
}
