// AdmiralBot's messages in a ship's conversation: served as AdmiralBot's only when Admiral's records say so.
package shipconv

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

// The exact words a ship is typed around AdmiralBot's message.
const (
	botLead  = "[Message from AdmiralBot, not the engineer] "
	botReply = "\n" + `Reply with: admiral message admiralbot "<your reply>"`
)

var botDay = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)

type botItem struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
	From string `json:"from"`
}

// seen is what an item says and who Admiral says said it.
type seen struct{ from, text string }

func byBot(text string) seen     { return seen{"admiralbot", text} }
func asServed(typed string) seen { return seen{"", typed} }
func (i botItem) seen() seen     { return seen{i.From, i.Text} }
func botSaid(items []botItem) (out []seen) {
	for _, it := range items {
		if it.Kind == "user" || it.Kind == "assistant" {
			out = append(out, it.seen())
		}
	}
	return out
}

// botRig is the fixture with a real state store and outcome log in one Admiral home.
type botRig struct {
	f     *fixture
	store *state.Store
	home  string
	n     int
}

func newBotRig(t *testing.T, f *fixture) *botRig {
	t.Helper()
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// The ships.Service has no session host, so the round lookups stay stubbed.
	if f.svc.rounds == nil {
		withRounds(f)
	}
	f.svc.Ships = &ships.Service{State: st, Launcher: &launcher.Launcher{Home: home}}
	return &botRig{f: f, store: st, home: home}
}

func (r *botRig) id() string {
	r.n++
	return fmt.Sprintf("m%d", r.n)
}

func (r *botRig) settle(ship, id, status string, err error) {
	r.f.t.Helper()
	if err == nil && status != state.MessageWaiting {
		err = r.store.SettleAdmiralBotMessage(ship, id, status)
	}
	if err != nil {
		r.f.t.Fatal(err)
	}
}

func (r *botRig) message(ship, text, status string) {
	r.f.t.Helper()
	id := r.id()
	r.settle(ship, id, status, r.store.AddAdmiralBotMessage(ship, "work", id, text, botDay))
}

func (r *botRig) delivered(ship, text string) {
	r.f.t.Helper()
	r.message(ship, text, state.MessageDelivered)
}

// logged writes one outcome record as Admiral would have at that moment.
func (r *botRig) logged(ship, event string, at time.Time, fields map[string]any) {
	r.f.t.Helper()
	w := outcomes.New(filepath.Join(r.home, "outcomes"), r.f.t.Logf)
	w.Now = func() time.Time { return at }
	var failed error
	w.Enqueue(outcomes.Record{Ship: ship, Event: event, Fields: fields}, func(err error) { failed = err })
	w.Close()
	if failed != nil {
		r.f.t.Fatal(failed)
	}
}

// typedIn is the record Admiral writes once it has typed AdmiralBot's words into a ship.
func (r *botRig) typedIn(ship string, at time.Time) {
	r.f.t.Helper()
	r.logged(ship, "resumed", at, map[string]any{"live": true, "via": "admiralbot"})
}

// claudeLine is one transcript line, the user's or the assistant's.
func claudeLine(kind, id string, at time.Time, text string) string {
	var content any = text
	if kind == "assistant" {
		content = []map[string]any{{"type": "text", "text": text}}
	}
	b, _ := json.Marshal(map[string]any{"type": kind, "uuid": id, "timestamp": at.Format("2006-01-02T15:04:05.000Z"),
		"message": map[string]any{"role": kind, "content": content}})
	return string(b) + "\n"
}

func botGet(t *testing.T, f *fixture, path string) []botItem {
	t.Helper()
	mux := http.NewServeMux()
	f.svc.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships/"+path, nil))
	body, _ := io.ReadAll(rec.Result().Body)
	return botDecode(t, rec.Code, body)
}

func botDecode(t *testing.T, code int, body []byte) []botItem {
	t.Helper()
	var p struct {
		State string    `json:"state"`
		Items []botItem `json:"items"`
	}
	if err := json.Unmarshal(body, &p); err != nil || code != 200 || p.State != "ok" {
		t.Fatalf("conversation = %d %s (%v), want ok", code, body, err)
	}
	return p.Items
}

func pushedItems(t *testing.T, m map[string]any) []botItem {
	t.Helper()
	b, err := json.Marshal(m["items"])
	var items []botItem
	if err == nil {
		err = json.Unmarshal(b, &items)
	}
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func wantSeen(t *testing.T, what string, items []botItem, want ...seen) {
	t.Helper()
	if got := botSaid(items); !slices.Equal(got, want) {
		t.Errorf("%s (from, text) = %q\nwant %q", what, got, want)
	}
}

// Every case also holds a delivered message, so one that marks nothing fails each of them.
func TestBotMessageInAShipsConversation(t *testing.T) {
	t.Parallel()
	const control = "Keep going."
	const msg = "Rebase on main, please.\n\n- then run `make lint`"
	typed := botLead + msg + botReply
	at := botDay.Add(10 * time.Minute)
	monthEnd := time.Date(2026, 11, 30, 23, 59, 50, 0, time.UTC)
	monthStart := time.Date(2026, 12, 1, 0, 0, 10, 0, time.UTC)
	record := func(ship string, off time.Duration) func(*botRig) {
		return func(r *botRig) { r.typedIn(ship, at.Add(off)) }
	}
	other := func(event string, fields map[string]any) func(*botRig) {
		return func(r *botRig) { r.logged("s", event, at.Add(5*time.Second), fields) }
	}
	stored := func(ship, text, status string) func(*botRig) {
		return func(r *botRig) { r.message(ship, text, status) }
	}
	for _, c := range []struct {
		name  string
		kind  string // "user" unless said
		at    time.Time
		typed string
		back  func(*botRig)
		want  seen
	}{
		{name: "a delivered message of several lines", typed: typed, back: stored("s", msg, state.MessageDelivered), want: byBot(msg)},
		{name: "a delivered nudge", typed: botLead + "Are you stuck?", want: byBot("Are you stuck?"), back: func(r *botRig) {
			id := r.id()
			r.settle("s", id, state.MessageDelivered, r.store.AddNudge("s", "work", id, "Are you stuck?", "0123", "quiet", botDay))
		}},
		{name: "a delivered PR notice", typed: botLead + "PR 7 has a failing check.", want: byBot("PR 7 has a failing check."), back: func(r *botRig) {
			id := r.id()
			r.settle("s", id, state.MessageDelivered, r.store.AddNotice("s", "work", id, "PR 7 has a failing check.", botDay))
		}},
		{name: "a harness trimmed the end of the message", typed: botLead + "Ship it.", back: stored("s", "Ship it.\n", state.MessageDelivered), want: byBot("Ship it.")},

		{name: "only a record, 20s after", typed: typed, back: record("s", 20*time.Second), want: byBot(msg)},
		{name: "only a record, 20s before", typed: typed, back: record("s", -20*time.Second), want: byBot(msg)},
		{name: "only a record, no reply line", typed: botLead + "Are you stuck?", back: record("s", time.Second), want: byBot("Are you stuck?")},
		{name: "only a record, in the next month's file", at: monthEnd, typed: typed, back: func(r *botRig) { r.typedIn("s", monthStart) }, want: byBot(msg)},
		{name: "only a record, in the month before's file", at: monthStart, typed: typed, back: func(r *botRig) { r.typedIn("s", monthEnd) }, want: byBot(msg)},

		{name: "no record at all", typed: typed, want: asServed(typed)},
		{name: "another ship's message", typed: typed, back: stored("t", msg, state.MessageDelivered), want: asServed(typed)},
		{name: "another ship's record", typed: typed, back: record("t", 5*time.Second), want: asServed(typed)},
		{name: "a record 45s after", typed: typed, back: record("s", 45*time.Second), want: asServed(typed)},
		{name: "a record 45s before", typed: typed, back: record("s", -45*time.Second), want: asServed(typed)},
		{name: "the engineer's record", typed: typed, back: other("resumed", map[string]any{"live": true}), want: asServed(typed)},
		{name: "AdmiralBot woke the ship", typed: typed, back: other("woken", map[string]any{"live": true, "via": "admiralbot"}), want: asServed(typed)},
		{name: "a resume that was not live", typed: typed, back: other("resumed", map[string]any{"via": "admiralbot"}), want: asServed(typed)},
		{name: "a message still waiting", typed: typed, back: stored("s", msg, state.MessageWaiting), want: asServed(typed)},
		{name: "an undelivered message", typed: typed, back: stored("s", msg, state.MessageUndelivered), want: asServed(typed)},
		{name: "a delivered message with other words", typed: typed, back: stored("s", "Something else.", state.MessageDelivered), want: asServed(typed)},
		{name: "the marker quoted later in the text", typed: "You were sent: " + typed, want: asServed("You were sent: " + typed), back: func(r *botRig) {
			r.delivered("s", msg)
			r.typedIn("s", at)
		}},
		{name: "the assistant repeating the words", kind: "assistant", typed: typed, want: asServed(typed), back: func(r *botRig) {
			r.delivered("s", msg)
			r.typedIn("s", at)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			r := newBotRig(t, f)
			r.delivered("s", control)
			if c.back != nil {
				c.back(r)
			}
			kind, when := c.kind, c.at
			if kind == "" {
				kind = "user"
			}
			if when.IsZero() {
				when = at
			}
			appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, botLead+control+botReply)+claudeLine(kind, "u-1", when, c.typed))
			f.ship("s", f.path("zz"))

			wantSeen(t, "page", botGet(t, f, "s/conversation"), byBot(control), c.want)
		})
	}
}

// The file is read again after the records change, so a record written since the last read counts.
func TestBotMessagePushedFromTheFileIsMarked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	f.ship("s", f.path("zz"))
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, botLead+"Before."+botReply))
	r.typedIn("s", botDay)
	wantSeen(t, "page", botGet(t, f, "s/conversation"), byBot("Before."))
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "s")
	sub.opened("s")

	r.delivered("s", "Stored.")
	appendTo(t, f.path("zz"), claudeLine("user", "u-1", botDay.Add(time.Minute), botLead+"Stored."+botReply))
	wantSeen(t, "push backed by the store", pushedItems(t, sub.next("the stored message")), byBot("Stored."))

	later := botDay.Add(2 * time.Minute)
	r.typedIn("s", later)
	appendTo(t, f.path("zz"), claudeLine("user", "u-2", later, botLead+"Logged."+botReply))
	wantSeen(t, "push backed by a record", pushedItems(t, sub.next("the logged message")), byBot("Logged."))

	wantSeen(t, "page read again", botGet(t, f, "s/conversation"), byBot("Before."), byBot("Stored."), byBot("Logged."))
}

func codexUser(id, text string, at time.Time) string {
	item := map[string]any{"type": "userMessage", "id": id, "content": []map[string]any{{"type": "text", "text": text}}}
	if !at.IsZero() {
		item["startedAtMs"] = at.UnixMilli()
	}
	b, _ := json.Marshal(item)
	return string(b)
}

func codexCompleted(thread, item string) string {
	return `{"method":"item/completed","params":{"item":` + item + `,"threadId":"` + thread + `","turnId":"t1"}}`
}

func TestBotMessageOnALiveCodexShipIsMarkedInPushesPageAndReset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	fake := newLiveFake(t)
	f.liveShip(fake, false)
	// The resumed thread's message has no time, so only the store can say it is AdmiralBot's.
	fake.more = "," + codexUser("um-2", botLead+"From history."+botReply, time.Time{})
	r.delivered("s", "From history.")
	f.startLive()
	f.serving(fake)
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "s")
	sub.opened("s")
	hello := asServed("hello from the server")

	r.typedIn("s", botDay)
	fake.push(codexCompleted(liveThread, codexUser("um-3", botLead+"Pushed."+botReply, botDay)))
	wantSeen(t, "push", pushedItems(t, sub.next("the pushed message")), byBot("Pushed."))
	wantSeen(t, "page", botGet(t, f, "s/conversation"), hello, byBot("From history."), byBot("Pushed."))

	fake.down()
	sub.next("the view, after the server went away")
	fake.up()
	wantSeen(t, "reset", pushedItems(t, sub.next("the server's conversation, once it is back")), hello, byBot("From history."))
}

func TestBotMessageIsNeverMarkedOnALiveCodexCrewBoat(t *testing.T) {
	t.Parallel()
	var r *botRig
	f, ship, boat := liveShipAndBoat(t, func(f *fixture) { r = newBotRig(t, f) })
	f.servingBoat(boat)
	typed := botLead + "Look here." + botReply
	r.delivered("s", "Look here.")
	r.typedIn("s", botDay)
	base := serve(t, f)
	onShip, onBoat := dial(t, base), dial(t, base)
	onShip.send("conversation_open", "s")
	onShip.opened("s")
	onBoat.openBoat("s", "mate")

	boat.push(codexCompleted(otherThread, codexUser("um-b", typed, botDay)))
	wantSeen(t, "the boat's push", pushedItems(t, onBoat.next("the boat's message")), asServed(typed))
	wantSeen(t, "the boat's page", botGet(t, f, "s/crew/mate/conversation"), asServed(boatGreeting), asServed(typed))

	ship.push(codexCompleted(liveThread, codexUser("um-s", typed, botDay)))
	wantSeen(t, "the ship's push", pushedItems(t, onShip.next("the ship's message")), byBot("Look here."))
}

func TestBotMessageIsNeverMarkedOnACrewBoatsFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	f.ship("alpha", f.path("zz"))
	f.svc.crew = func(_ ships.Ship, name string) (sessionhost.Crew, string, bool) {
		return sessionhost.Crew{Name: "rev", Harness: "claude", Launched: "L2", Transcript: f.path("yy")}, f.cfg, name == "rev"
	}
	typed := botLead + "Look here." + botReply
	r.delivered("alpha", "Look here.")
	r.typedIn("alpha", botDay)
	if err := os.MkdirAll(filepath.Dir(f.path("yy")), 0o755); err != nil {
		t.Fatal(err)
	}
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, typed))
	appendTo(t, f.path("yy"), claudeLine("user", "u-0", botDay, typed))
	sub := dial(t, serve(t, f))
	sub.openBoat("alpha", "rev")

	appendTo(t, f.path("yy"), claudeLine("user", "u-1", botDay, typed))
	wantSeen(t, "the boat's push", pushedItems(t, sub.next("the boat's message")), asServed(typed))
	wantSeen(t, "the boat's page", botGet(t, f, "alpha/crew/rev/conversation"), asServed(typed), asServed(typed))
	wantSeen(t, "the ship's page", botGet(t, f, "alpha/conversation"), byBot("Look here."))
}

func TestBotMessageInPastRoundsIsMarked(t *testing.T) {
	t.Parallel()
	// The time userAt gives every line.
	then := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		name   string
		moored bool
	}{{"a moored ship", true}, {"a woken ship", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			rounds := withRounds(f)
			r := newBotRig(t, f)
			first := rounds.round(1, botLead+"Stored."+botReply)
			second := rounds.round(2, botLead+"Logged."+botReply)
			want := []seen{byBot("Stored."), byBot("Logged.")}
			// Records go by the session; the ship's name differs.
			r.delivered("alpha", "Stored.")
			r.typedIn("alpha", then)
			if c.moored {
				rounds.moored("alpha", "claude", first, second)
			} else {
				rounds.hist["alpha-name"] = []moor.Round{first, second}
				appendTo(t, f.path("zz"), claudeLine("user", "u-0", then, botLead+"Now."+botReply))
				f.ship("alpha", f.path("zz"))
				rounds.live["alpha"] = 3
				f.svc.ship = func(session string) (ships.Ship, bool) {
					return ships.Ship{Session: session, Name: session + "-name", Harness: "claude", Launched: "L1", Fleet: "work"}, session == "alpha"
				}
				want = append(want, byBot("Now."))
			}
			wantSeen(t, "page", botGet(t, f, "alpha/conversation"), want...)
		})
	}
}

func TestBotMessageInAnEndedShipsRecordedConversationIsMarked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	r.delivered("alpha", "Stored.")
	logged := botDay.Add(time.Minute)
	r.typedIn("alpha", logged)
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, botLead+"Stored."+botReply)+
		claudeLine("user", "u-1", logged, botLead+"Logged."+botReply))

	code, body := f.svc.RecordedConversation("alpha", "claude", "fleet", "1700000000000000000 launch "+f.path("zz"),
		"'/bin/claude' '--session-id' '"+sid+"' '--' 'go'", "", "", "")
	wantSeen(t, "recorded conversation", botDecode(t, code, body), byBot("Stored."), byBot("Logged."))
}
