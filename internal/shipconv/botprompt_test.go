// AdmiralBot's next prompt and wake text show as AdmiralBot's in a ship's conversation, and only where Admiral's own record says so.
package shipconv

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/ships"
)

type part struct {
	Text string `json:"text"`
	From string `json:"from"`
}

type partItem struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	From  string `json:"from"`
	Parts []part `json:"parts"`
}

// shown is what a user item says, who the server says said it, and the parts it is split into.
type shown struct {
	Text, From string
	Parts      []part
}

func plain(text string) shown { return shown{Text: text} }
func card(text string) shown  { return shown{Text: text, From: "admiralbot"} }

// woke is a wake's first prompt: whole, with only AdmiralBot's words marked. An empty before or after has no part.
func woke(prompt, before, words, after string) shown {
	var parts []part
	if before != "" {
		parts = append(parts, part{Text: before})
	}
	parts = append(parts, part{Text: words, From: "admiralbot"})
	if after != "" {
		parts = append(parts, part{Text: after})
	}
	return shown{Text: prompt, Parts: parts}
}

func shownOf(items []partItem) (out []shown) {
	for _, it := range items {
		if it.Kind == "user" {
			out = append(out, shown{it.Text, it.From, it.Parts})
		}
	}
	return out
}

func wantShown(t *testing.T, what string, items []partItem, want ...shown) {
	t.Helper()
	if got := shownOf(items); !reflect.DeepEqual(got, want) {
		t.Errorf("%s user items = %+q\nwant %+q", what, got, want)
	}
}

func partGet(t *testing.T, f *fixture, path string) []partItem {
	t.Helper()
	mux := http.NewServeMux()
	f.svc.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships/"+path, nil))
	body, _ := io.ReadAll(rec.Result().Body)
	return partDecode(t, rec.Code, body)
}

func partDecode(t *testing.T, code int, body []byte) []partItem {
	t.Helper()
	var p struct {
		State string     `json:"state"`
		Items []partItem `json:"items"`
	}
	if err := json.Unmarshal(body, &p); err != nil || code != 200 || p.State != "ok" {
		t.Fatalf("conversation = %d %.2000s (%v), want ok", code, body, err)
	}
	return p.Items
}

func pushedParts(t *testing.T, m map[string]any) []partItem {
	t.Helper()
	b, err := json.Marshal(m["items"])
	var items []partItem
	if err == nil {
		err = json.Unmarshal(b, &items)
	}
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// sentRange is the send a record holds: where AdmiralBot's words are in the prompt, and a hash up to their end.
func sentRange(at time.Time, prompt string, start, end int) map[string]any {
	sum := sha256.Sum256([]byte(prompt[:min(max(end, 0), len(prompt))]))
	return map[string]any{"at": at.UnixMilli(), "start": start, "end": end, "sha256": hex.EncodeToString(sum[:])}
}

// nextSent is the record of AdmiralBot's next prompt, typed at at and written a second later.
func (r *botRig) nextSent(ship, words string, at time.Time) {
	r.f.t.Helper()
	r.logged(ship, "resumed", at.Add(time.Second), map[string]any{"live": true, "via": "admiralbot", "sent": sentRange(at, words, 0, len(words))})
}

// wakeSent is the record of AdmiralBot's wake, whose words are prompt[start:end], launched at at.
func (r *botRig) wakeSent(ship, prompt string, start, end int, at time.Time) {
	r.f.t.Helper()
	r.logged(ship, "woken", at.Add(time.Second), map[string]any{"round": 1, "by": "hand", "via": "admiralbot",
		"launched": at.Add(time.Second).Format(time.RFC3339), "sent": sentRange(at, prompt, start, end)})
}

// commandLine is a user line as Claude Code records a prompt that opens with a slash command.
func commandLine(id string, at time.Time, prompt string) string {
	name, args, _ := strings.Cut(strings.TrimPrefix(prompt, "/"), " ")
	return claudeLine("user", id, at, "<command-message>"+name+"</command-message>\n<command-name>/"+name+"</command-name>\n<command-args>"+args+"</command-args>")
}

const (
	resume    = "/commodore resume run-7"
	afterWake = "## Your pull requests\n\n- https://github.com/acme/widgets/pull/7\n\nYou are Admiral ship Saltpaw."
	// Words with line breaks and characters of more than one byte.
	botWords = "Rebase on main.\n\nThen run the « café » checks — ✓."
)

// Every case also holds a next prompt of AdmiralBot's that must be marked, so one that marks nothing fails each of them.
func TestBotPromptAndWakeTextInAShipsConversation(t *testing.T) {
	t.Parallel()
	at := botDay.Add(10 * time.Minute)
	const control, one = "Control: push when green.", "Update the docs."
	wake := resume + " " + botWords + "\n\n" + afterWake
	start, end := len(resume)+1, len(resume)+1+len(botWords)
	noResume := botWords + "\n\n" + afterWake
	slashResume := "/jasonbuffin:ship-it resume run-7 " + botWords + "\n\n" + afterWake
	slashStart := len("/jasonbuffin:ship-it resume run-7 ")
	type line struct {
		after   time.Duration // after the send
		text    string
		command bool
		want    shown
	}
	nextSent := func(ship, words string) func(*botRig) {
		return func(r *botRig) { r.nextSent(ship, words, at) }
	}
	wakeSent := func(prompt string, start, end int) func(*botRig) {
		return func(r *botRig) { r.wakeSent("s", prompt, start, end, at) }
	}
	resumed := func(fields map[string]any) func(*botRig) {
		return func(r *botRig) { r.logged("s", "resumed", at.Add(time.Second), fields) }
	}
	one2s := func(want shown) []line { return []line{{after: 2 * time.Second, text: want.Text, want: want}} }
	accent := len("Cross the caf") + 1 // inside the two bytes of é
	for _, c := range []struct {
		name  string
		back  func(*botRig)
		lines []line
	}{
		{"a next prompt of one line", nextSent("s", one), one2s(card(one))},
		{"a next prompt of several lines", nextSent("s", botWords), one2s(card(botWords))},
		{"a next prompt recorded 30s after it was typed", nextSent("s", one), []line{{after: 30 * time.Second, text: one, want: card(one)}}},

		{"a wake with a resume text", wakeSent(wake, start, end), one2s(woke(wake, resume, botWords, afterWake))},
		{"a wake whose resume text is a slash command Claude records in tags", wakeSent(slashResume, slashStart, slashStart+len(botWords)),
			[]line{{after: 2 * time.Second, text: slashResume, command: true, want: woke(slashResume, "/jasonbuffin:ship-it resume run-7", botWords, afterWake)}}},
		{"a wake with no resume text", wakeSent(noResume, 0, len(botWords)), one2s(woke(noResume, "", botWords, afterWake))},
		{"a wake with nothing after the words", wakeSent(resume+" "+one, start, start+len(one)), one2s(woke(resume+" "+one, resume, one, ""))},
		{"a wake whose first item came 110s after the launch", wakeSent(wake, start, end),
			[]line{{after: 110 * time.Second, text: wake, want: woke(wake, resume, botWords, afterWake)}}},

		{"the same words typed again later", nextSent("s", one), []line{
			{after: 2 * time.Second, text: one, want: card(one)},
			{after: 45 * time.Second, text: one, want: plain(one)},
		}},
		{"a next prompt item over 30s after its record", nextSent("s", one), []line{{after: 45 * time.Second, text: one, want: plain(one)}}},
		{"other words of the same length", nextSent("s", one), one2s(plain("Update the code."))},
		{"the engineer's same words just before and just after", nextSent("s", one), []line{
			{after: -time.Second, text: one, want: plain(one)},
			{after: 2 * time.Second, text: one, want: card(one)},
			{after: 4 * time.Second, text: one, want: plain(one)},
		}},
		{"the words at the start of a longer text", nextSent("s", one), one2s(plain(one + " And the changelog."))},
		{"the words quoted inside a text", nextSent("s", one), one2s(plain("You were told: " + one))},
		{"another ship's record", nextSent("t", one), one2s(plain(one))},
		{"a record without via", resumed(map[string]any{"live": true, "sent": sentRange(at, one, 0, len(one))}), one2s(plain(one))},
		{"a resume that was not live", resumed(map[string]any{"via": "admiralbot", "sent": sentRange(at, one, 0, len(one))}), one2s(plain(one))},
		{"a wake via AdmiralBot with no added text", func(r *botRig) {
			r.logged("s", "woken", at.Add(time.Second), map[string]any{"round": 1, "by": "hand", "via": "admiralbot", "launched": at.Add(time.Second).Format(time.RFC3339)})
		}, one2s(plain(resume + "\n\n" + afterWake))},
		{"a wake prompt with another resume text of the same length", wakeSent(wake, start, end),
			one2s(plain("/commodore resume run-8 " + botWords + "\n\n" + afterWake))},
		{"a wake prompt whose words run on into other text", wakeSent(wake, start, end),
			one2s(plain(resume + " " + botWords + " Or do not.\n\n" + afterWake))},
		{"a wake item over 2 minutes after the launch", wakeSent(wake, start, end), []line{{after: 3 * time.Minute, text: wake, want: plain(wake)}}},
		{"a wake item from before the send", wakeSent(wake, start, end), []line{{after: -time.Second, text: wake, want: plain(wake)}}},

		{"a range that ends past the text", wakeSent(wake, start, len(wake)+1), one2s(plain(wake))},
		{"a range that starts after its end", wakeSent(wake, end, start), one2s(plain(wake))},
		{"a range that starts before the text", wakeSent(wake, -1, end), one2s(plain(wake))},
		{"a range that starts inside a character", wakeSent("Cross the café now", accent, len("Cross the café now")), one2s(plain("Cross the café now"))},
		{"a range that ends inside a character", wakeSent("Cross the café\n\nnow", 0, accent), one2s(plain("Cross the café\n\nnow"))},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			r := newBotRig(t, f)
			r.nextSent("s", control, botDay)
			c.back(r)
			transcript := claudeLine("user", "u-0", botDay.Add(time.Second), control)
			want := []shown{card(control)}
			for i, l := range c.lines {
				id := fmt.Sprintf("u-%d", i+1)
				if l.command {
					transcript += commandLine(id, at.Add(l.after), l.text)
				} else {
					transcript += claudeLine("user", id, at.Add(l.after), l.text)
				}
				want = append(want, l.want)
			}
			appendTo(t, f.path("zz"), transcript)
			f.ship("s", f.path("zz"))

			wantShown(t, "page", partGet(t, f, "s/conversation"), want...)
		})
	}
}

func TestBotPromptAtTheTopOfAPageIsJudgedAgainstTheEarlierOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	const words = "Update the docs."
	r.nextSent("s", words, botDay)
	transcript := claudeLine("user", "u-bot", botDay.Add(2*time.Second), words) + claudeLine("user", "u-eng", botDay.Add(5*time.Second), words)
	// With the engineer's line these fill the newest page of 200 items exactly.
	for i := range 199 {
		transcript += claudeLine("assistant", fmt.Sprintf("a-%d", i), botDay.Add(10*time.Second), "Working.")
	}
	appendTo(t, f.path("zz"), transcript)
	f.ship("s", f.path("zz"))

	newest := partGet(t, f, "s/conversation")
	if len(newest) != 200 {
		t.Fatalf("newest page holds %d items, want 200", len(newest))
	}
	wantShown(t, "newest page", newest, plain(words))
	wantShown(t, "earlier page", partGet(t, f, "s/conversation?before="+newest[0].ID), card(words))
}

func TestBotPromptWithNothingReadableBeforeItIsServedAsTyped(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	const words = "Update the docs."
	r.nextSent("s", words, botDay)
	// A line longer than the window the server reads leaves the item with nothing readable before it.
	appendTo(t, f.path("zz"), claudeLine("assistant", "a-0", botDay, strings.Repeat("x", 9<<20))+
		claudeLine("user", "u-bot", botDay.Add(2*time.Second), words))
	f.ship("s", f.path("zz"))

	wantShown(t, "the page", partGet(t, f, "s/conversation"), plain(words))
}

// movedBot is a moored ship whose one round, after round 0, has the given transcript and AdmiralBot's next prompt recorded.
func movedBot(t *testing.T, words, transcript string) *fixture {
	t.Helper()
	f := newFixture(t)
	rs := withRounds(f)
	newBotRig(t, f).nextSent("m", words, botDay)
	path := filepath.Join(f.cfg, "projects", "zz", rsid(1)+".jsonl")
	appendTo(t, path, transcript)
	rs.moored("m", "claude", rs.round(0, "zero"), moor.Round{Round: 1, SessionID: rsid(1), Fleet: "work", Transcript: path, Started: botDay.Add(-time.Hour), Ended: botDay.Add(time.Hour)})
	return f
}

func TestBotPromptAtTheTopOfAMooredShipsPageIsJudgedAgainstTheEarlierOne(t *testing.T) {
	t.Parallel()
	const words = "Update the docs."
	transcript := claudeLine("user", "u-bot", botDay.Add(2*time.Second), words) + claudeLine("user", "u-eng", botDay.Add(5*time.Second), words)
	for i := range 199 {
		transcript += claudeLine("assistant", fmt.Sprintf("a-%d", i), botDay.Add(10*time.Second), "Working.")
	}
	f := movedBot(t, words, transcript)

	newest := partGet(t, f, "m/conversation")
	if len(newest) != 200 {
		t.Fatalf("newest page holds %d items, want 200", len(newest))
	}
	wantShown(t, "newest page", newest, plain(words))
	wantShown(t, "earlier page", partGet(t, f, "m/conversation?before="+newest[0].ID), plain("zero"), card(words))
}

func TestBotPromptAfterTheCutOfARoundIsServedAsTyped(t *testing.T) {
	t.Parallel()
	const words = "Update the docs."
	// The long line leaves AdmiralBot's copy outside the part of the round the server reads.
	f := movedBot(t, words, claudeLine("user", "u-bot", botDay.Add(2*time.Second), words)+
		claudeLine("assistant", "a-0", botDay.Add(3*time.Second), strings.Repeat("x", 9<<20))+
		claudeLine("user", "u-eng", botDay.Add(5*time.Second), words))

	wantShown(t, "the page", partGet(t, f, "m/conversation"), plain("zero"), plain(words))
}

func TestBotPromptAfterAnUntimedCopyIsServedAsTyped(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	const words = "Update the docs."
	r.nextSent("s", words, botDay)
	untimed := `{"type":"user","uuid":"u-untimed","message":{"role":"user","content":"` + words + `"}}` + "\n"
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay.Add(-time.Second), "Start.")+untimed+
		claudeLine("user", "u-eng", botDay.Add(5*time.Second), words))
	f.ship("s", f.path("zz"))

	wantShown(t, "the page", partGet(t, f, "s/conversation"), plain("Start."), plain(words), plain(words))
}

func TestBotPromptAndWakeTextPushedFromTheFileAreMarked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	f.ship("s", f.path("zz"))
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay, "Start."))
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "s")
	sub.opened("s")

	r.nextSent("s", botWords, botDay.Add(time.Minute))
	appendTo(t, f.path("zz"), claudeLine("user", "u-1", botDay.Add(time.Minute+time.Second), botWords))
	wantShown(t, "the next prompt's push", pushedParts(t, sub.next("the next prompt")), card(botWords))
	// The push of a later copy holds no earlier item, and the mark is already taken.
	appendTo(t, f.path("zz"), claudeLine("user", "u-1b", botDay.Add(time.Minute+2*time.Second), botWords))
	wantShown(t, "the push of the engineer's copy", pushedParts(t, sub.next("the copy")), plain(botWords))

	wake := resume + " " + botWords + "\n\n" + afterWake
	r.wakeSent("s", wake, len(resume)+1, len(resume)+1+len(botWords), botDay.Add(time.Hour))
	appendTo(t, f.path("zz"), claudeLine("user", "u-2", botDay.Add(time.Hour+time.Second), wake))
	wantShown(t, "the wake's push", pushedParts(t, sub.next("the wake")), woke(wake, resume, botWords, afterWake))
}

func TestBotPromptOnALiveCodexShipIsMarkedInPushesPageAndReset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	fake := newLiveFake(t)
	f.liveShip(fake, false)
	wake := resume + " " + botWords + "\n\n" + afterWake
	fake.more = "," + codexUser("um-wake", wake, botDay.Add(time.Second))
	r.wakeSent("s", wake, len(resume)+1, len(resume)+1+len(botWords), botDay)
	woken := woke(wake, resume, botWords, afterWake)
	f.startLive()
	f.serving(fake)
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "s")
	sub.opened("s")
	hello := plain("hello from the server")

	const words, untimed = "Update the docs.", "Tag the release."
	r.nextSent("s", words, botDay.Add(time.Minute))
	fake.push(codexCompleted(liveThread, codexUser("um-next", words, botDay.Add(time.Minute+time.Second))))
	wantShown(t, "push", pushedParts(t, sub.next("the next prompt")), card(words))
	fake.push(codexCompleted(liveThread, codexUser("um-again", words, botDay.Add(time.Minute+2*time.Second))))
	wantShown(t, "push of the engineer's copy", pushedParts(t, sub.next("the copy")), plain(words))
	// An item with no time cannot be matched to a send.
	r.nextSent("s", untimed, botDay.Add(2*time.Minute))
	fake.push(codexCompleted(liveThread, codexUser("um-untimed", untimed, time.Time{})))
	wantShown(t, "push of an item with no time", pushedParts(t, sub.next("the untimed item")), plain(untimed))
	wantShown(t, "page", partGet(t, f, "s/conversation"), hello, woken, card(words), plain(words), plain(untimed))

	fake.down()
	sub.next("the view, after the server went away")
	fake.up()
	wantShown(t, "reset", pushedParts(t, sub.next("the server's conversation, once it is back")), hello, woken)
}

// The crew boat holds the same words at the same time as the ship, so only whose conversation it is differs.
func TestBotPromptIsNeverMarkedOnACrewBoat(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	f.ship("alpha", f.path("zz"))
	f.svc.crew = func(_ ships.Ship, name string) (sessionhost.Crew, string, bool) {
		return sessionhost.Crew{Name: "rev", Harness: "claude", Launched: "L2", Transcript: f.path("yy")}, f.cfg, name == "rev"
	}
	const words = "Look here."
	r.nextSent("alpha", words, botDay)
	if err := os.MkdirAll(filepath.Dir(f.path("yy")), 0o755); err != nil {
		t.Fatal(err)
	}
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay.Add(time.Second), words))
	appendTo(t, f.path("yy"), claudeLine("user", "u-0", botDay.Add(time.Second), words))

	wantShown(t, "the boat's page", partGet(t, f, "alpha/crew/rev/conversation"), plain(words))
	wantShown(t, "the ship's page", partGet(t, f, "alpha/conversation"), card(words))
}

func TestBotPromptAndWakeTextInPastRoundsAreMarked(t *testing.T) {
	t.Parallel()
	// The time userAt gives every line.
	then := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const words = "Update the docs."
	wake := resume + " " + botWords + "\n\n" + afterWake
	for _, c := range []struct {
		name   string
		moored bool
	}{{"a moored ship", true}, {"a woken ship", false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			rounds := withRounds(f)
			r := newBotRig(t, f)
			history := []moor.Round{rounds.round(1, words), rounds.round(2, wake)}
			r.nextSent("alpha", words, then.Add(-time.Second))
			r.wakeSent("alpha", wake, len(resume)+1, len(resume)+1+len(botWords), then.Add(-time.Second))
			want := []shown{card(words), woke(wake, resume, botWords, afterWake)}
			if c.moored {
				rounds.moored("alpha", "claude", history...)
			} else {
				rounds.hist["alpha-name"] = history
				appendTo(t, f.path("zz"), claudeLine("user", "u-0", then.Add(time.Hour), "Carry on."))
				f.ship("alpha", f.path("zz"))
				rounds.live["alpha"] = 3
				f.svc.ship = func(session string) (ships.Ship, bool) {
					return ships.Ship{Session: session, Name: session + "-name", Harness: "claude", Launched: "L1", Fleet: "work"}, session == "alpha"
				}
				want = append(want, plain("Carry on."))
			}
			wantShown(t, "page", partGet(t, f, "alpha/conversation"), want...)
		})
	}
}

func TestBotPromptAndWakeTextInAnEndedShipsRecordedConversationAreMarked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := newBotRig(t, f)
	const words = "Update the docs."
	wake := resume + " " + botWords + "\n\n" + afterWake
	r.wakeSent("alpha", wake, len(resume)+1, len(resume)+1+len(botWords), botDay)
	r.nextSent("alpha", words, botDay.Add(time.Hour))
	appendTo(t, f.path("zz"), claudeLine("user", "u-0", botDay.Add(time.Second), wake)+
		claudeLine("user", "u-1", botDay.Add(time.Hour+time.Second), words))

	code, body := f.svc.RecordedConversation("alpha", "claude", "fleet", "1700000000000000000 launch "+f.path("zz"),
		"'/bin/claude' '--session-id' '"+sid+"' '--' 'go'", "", "", "")
	wantShown(t, "recorded conversation", partDecode(t, code, body), woke(wake, resume, botWords, afterWake), card(words))
}
