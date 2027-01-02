package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/testexe"
)

// Need cards for a ship's pending review and finding cards, beside the question card in needcard_test.go.

const reviewURL = "https://github.com/acme/widgets/pull/7"

func needReview(id, created, summary string, reviewID int) map[string]any {
	return map[string]any{"version": 1, "id": id, "kind": "review", "created": created, "title": "Review PR 7",
		"review": map[string]any{"pr_url": reviewURL, "review_id": reviewID, "summary": summary}}
}

func findingCard(id, proposalKind string) map[string]any {
	c := map[string]any{"id": id, "source": "review", "quote": "q " + id, "verdict": "agree", "reason": "because " + id, "evidence": []string{}}
	if proposalKind != "" {
		c["proposal"] = map[string]any{"kind": proposalKind, "content": "proposal for " + id}
	} else {
		c["proposal"] = nil
	}
	return c
}

// needFindings holds one card per proposal kind: a diff, no proposal, a reply.
func needFindings(id, created string, cards ...map[string]any) map[string]any {
	if len(cards) == 0 {
		cards = []map[string]any{findingCard("c1", "diff"), findingCard("c2", ""), findingCard("c3", "reply")}
	}
	return map[string]any{"version": 1, "id": id, "kind": "findings", "created": created, "title": "Findings on PR 7",
		"findings": map[string]any{"cards": cards}}
}

func (r *needRig) item(session, name string, v any) {
	r.t.Helper()
	r.write(session, name+".json", v)
}

// fakeGH is a gh on PATH that logs each call (arguments and stdin) and answers from files in its directory.
type fakeGH struct {
	t   *testing.T
	dir string
}

const fakeGHScript = `#!/bin/sh
d="$FAKEGH_DIR"
in=""
case "$*" in *--input*) in=$(cat);; esac
printf '%s | %s\n' "$*" "$in" >> "$d/calls"
if [ -f "$d/hold" ]; then
  while [ ! -f "$d/release" ]; do sleep 0.05; done
fi
if [ -f "$d/fail" ]; then cat "$d/fail" >&2; exit 1; fi
case "$*" in
  *"--method GET"*/reviews/*) cat "$d/review.json";;
  *) echo '{}';;
esac
`

func newFakeGH(t *testing.T) *fakeGH {
	t.Helper()
	g := &fakeGH{t: t, dir: t.TempDir()}
	bin := t.TempDir()
	testexe.Write(t, filepath.Join(bin, "gh"), fakeGHScript)
	g.put("review.json", `{"state":"PENDING","body":"the body on GitHub"}`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKEGH_DIR", g.dir)
	return g
}

func (g *fakeGH) put(name, content string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), []byte(content), 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g *fakeGH) calls() []string {
	b, _ := os.ReadFile(filepath.Join(g.dir, "calls"))
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// outcomesOf is the outcome records written for a ship so far, without the stamp fields.
func (r *needRig) outcomesOf(ship string) []map[string]any {
	files, _ := filepath.Glob(filepath.Join(r.home, "outcomes", "*.jsonl"))
	var out []map[string]any
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, line := range strings.Split(string(b), "\n") {
			var rec map[string]any
			if line == "" || json.Unmarshal([]byte(line), &rec) != nil || rec["ship"] != ship {
				continue
			}
			delete(rec, "ts")
			delete(rec, "v")
			delete(rec, "ship")
			out = append(out, rec)
		}
	}
	return out
}

func (r *needRig) answerOf(session, id string) map[string]any {
	r.t.Helper()
	b, ok := r.answerFile(session, id)
	if !ok {
		r.t.Fatalf("no answer file for %s/%s", session, id)
	}
	var a map[string]any
	if err := json.Unmarshal(b, &a); err != nil {
		r.t.Fatalf("answer file %s: %v", b, err)
	}
	delete(a, "answered")
	return a
}

func (r *needRig) cardFor(fleet, item string) needEntry {
	r.t.Helper()
	var got needEntry
	waitFor(r.t, "a card for item "+item+" in the "+fleet+" chat", func() bool {
		for _, c := range r.logged(fleet) {
			if c.Card.Item == item {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

func rawCard(t *testing.T, e needEntry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAShipsReviewAndFindingsEachPostOneNeedCardInItsFleetsChatWhetherOrNotThatChatIsOn(t *testing.T) {
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
	r.item("s-off", "rv-2", needReview("rv-2", "2026-11-20T10:01:00Z", "sum", 12))
	r.item("s-home", "fd-1", needFindings("fd-1", "2026-11-20T10:02:00Z"))
	r.item("s-off", "fd-2", needFindings("fd-2", "2026-11-20T10:03:00Z"))
	for _, ship := range []string{"nofleet", "orphan", "s-ghost", "_chat-work", "_admiral"} {
		r.item(ship, "rv-x", needReview("rv-x", "2026-11-20T10:04:00Z", "sum", 13))
		r.item(ship, "fd-x", needFindings("fd-x", "2026-11-20T10:05:00Z"))
	}
	r.start()

	work := r.waitLogged("work", 1)
	off := r.waitLogged("off", 2)
	home := r.waitLogged("home", 1)
	holdCards(t, 300*time.Millisecond, func() string {
		if n := len(r.logged("work")) + len(r.logged("off")) + len(r.logged("home")); n != 4 {
			return "the chats hold more or fewer than the four cards of the four ship-level items of a fleet, so an item of no fleet, an unknown fleet, the chat or _admiral posted one"
		}
		return ""
	})
	if c := work[0].Card; c.Ship != "s-work" || c.Item != "rv-1" || c.ItemKind != "review" || c.State != "open" {
		t.Errorf("work's card = %+v, want the open review card of s-work/rv-1", c)
	}
	if c := home[0].Card; c.Ship != "s-home" || c.Item != "fd-1" || c.ItemKind != "findings" || c.State != "open" {
		t.Errorf("home's card = %+v, want the open findings card of s-home/fd-1", c)
	}
	kinds := map[string]string{}
	for _, c := range off {
		kinds[c.Card.Item] = c.Card.ItemKind
	}
	if !reflect.DeepEqual(kinds, map[string]string{"rv-2": "review", "fd-2": "findings"}) {
		t.Errorf("a fleet with its chat off holds cards %v, want its review and its findings card", kinds)
	}
	if work[0].Text != "Review PR 7" {
		t.Errorf("review card text = %q, want the item's title", work[0].Text)
	}

	r.restart()
	r.in.Refresh()
	holdCards(t, 300*time.Millisecond, func() string {
		if n := len(r.logged("work")) + len(r.logged("off")) + len(r.logged("home")); n != 4 {
			return "a second pass or a restart posted a card again, or lost one"
		}
		return ""
	})
}

func TestAReviewCardCarriesTheThreeEventsAndDiscardAndAFindingsCardWhatItOffersPerFinding(t *testing.T) {
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
	r.item("s-work", "fd-1", needFindings("fd-1", "2026-11-20T10:02:00Z"))
	r.start()
	r.waitLogged("work", 2)

	review := rawCard(t, r.cardFor("work", "rv-1"))
	if got, _ := json.Marshal(review["events"]); string(got) != `["COMMENT","APPROVE","REQUEST_CHANGES"]` {
		t.Errorf("review card events = %s, want [\"COMMENT\",\"APPROVE\",\"REQUEST_CHANGES\"]", got)
	}
	if review["discard"] != true {
		t.Errorf("review card discard = %v, want true: the card offers Discard", review["discard"])
	}

	if review["pr_url"] != reviewURL {
		t.Errorf("review card pr_url = %v, want %s: Edit needs the pull request's link", review["pr_url"], reviewURL)
	}

	findings := rawCard(t, r.cardFor("work", "fd-1"))
	b, _ := json.Marshal(findings["cards"])
	want := `[{"id":"c1","proposal":{"kind":"diff","content":"proposal for c1"}},{"id":"c2","proposal":null},{"id":"c3","proposal":{"kind":"reply","content":"proposal for c3"}}]`
	var gotCards, wantCards []map[string]any
	_ = json.Unmarshal(b, &gotCards)
	_ = json.Unmarshal([]byte(want), &wantCards)
	for i := range gotCards { // only the fields the choices need; the item's own text is the web's to show
		for k := range gotCards[i] {
			if k != "id" && k != "proposal" {
				delete(gotCards[i], k)
			}
		}
	}
	if !reflect.DeepEqual(gotCards, wantCards) {
		t.Errorf("findings card cards = %s, want each finding's id and proposal (kind and content, or null): %s", b, want)
	}
}

type twinSide struct {
	calls    []string
	answer   map[string]any
	outcomes []map[string]any
}

// twins runs the Inbox's own action on s-work's item and the card's tap on s-home's twin of it, and returns both sides.
func (r *needRig) twins(t *testing.T, g *fakeGH, item string, viaInbox func() error, viaCard func() *httptest.ResponseRecorder, wantOutcomes int) (inboxSide, cardSide twinSide, rec *httptest.ResponseRecorder) {
	t.Helper()
	before := len(g.calls())
	if err := viaInbox(); err != nil {
		t.Fatalf("the Inbox's own action: %v", err)
	}
	inboxSide.calls = g.calls()[before:]
	before = len(g.calls())
	rec = viaCard()
	if rec.Code != http.StatusOK {
		t.Fatalf("the card's tap = %d %s, want 200", rec.Code, rec.Body)
	}
	cardSide.calls = g.calls()[before:]
	inboxSide.answer, cardSide.answer = r.answerOf("s-work", item), r.answerOf("s-home", item)
	waitFor(t, "both ships' outcome records written", func() bool {
		return len(r.outcomesOf("s-work")) >= wantOutcomes && len(r.outcomesOf("s-home")) >= wantOutcomes
	})
	inboxSide.outcomes, cardSide.outcomes = r.outcomesOf("s-work"), r.outcomesOf("s-home")
	return
}

func sameSide(t *testing.T, in, card twinSide) {
	t.Helper()
	if !reflect.DeepEqual(in.calls, card.calls) {
		t.Errorf("gh calls through the card = %q, want the Inbox's %q", card.calls, in.calls)
	}
	if !reflect.DeepEqual(in.answer, card.answer) {
		t.Errorf("answer file through the card = %v, want the Inbox's %v", card.answer, in.answer)
	}
	if !reflect.DeepEqual(in.outcomes, card.outcomes) {
		t.Errorf("outcome records through the card = %v, want the Inbox's %v", card.outcomes, in.outcomes)
	}
}

func TestAnsweringAReviewCardSubmitsThroughTheInboxsPathWithTheSameGhCallsAnswerAndOutcome(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "the summary", 11))
	r.item("s-home", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "the summary", 11))
	r.start()
	card := r.waitLogged("home", 1)[0]

	in, cd, rec := r.twins(t, g, "rv-1",
		func() error {
			_, err := r.in.SubmitReview("s-work", "rv-1", inbox.SubmitRequest{Event: "APPROVE", Edited: true})
			return err
		},
		func() *httptest.ResponseRecorder {
			return r.post("home", card.ID, map[string]any{"event": "APPROVE", "edited": true})
		}, 1)
	if len(in.calls) != 2 || !strings.Contains(in.calls[1], "/events") || !strings.Contains(in.calls[1], `"event":"APPROVE"`) {
		t.Fatalf("the Inbox's own submit made gh calls %q, want a GET and a POST of the APPROVE event: the comparison would prove nothing", in.calls)
	}
	sameSide(t, in, cd)
	if !strings.Contains(rec.Body.String(), `"answered":"rv-1"`) || !strings.Contains(rec.Body.String(), `"action":"submitted"`) {
		t.Errorf("answer body = %s, want the Inbox's {\"answered\":\"rv-1\",\"action\":\"submitted\"}", rec.Body)
	}
	if cd.outcomes[0]["event"] != "review_submitted" || cd.outcomes[0]["review_event"] != "APPROVE" || cd.outcomes[0]["edited"] != true {
		t.Errorf("outcome = %v, want review_submitted with review_event APPROVE and edited true", cd.outcomes)
	}
	r.waitState("home", card.ID, "answered", "chat")
}

func TestAnsweringAReviewCardWithDiscardDiscardsThroughTheInboxsPath(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "the summary", 11))
	r.item("s-home", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "the summary", 11))
	r.start()
	card := r.waitLogged("home", 1)[0]

	in, cd, _ := r.twins(t, g, "rv-1",
		func() error { _, err := r.in.DiscardReview("s-work", "rv-1"); return err },
		func() *httptest.ResponseRecorder { return r.post("home", card.ID, map[string]any{"discard": true}) }, 1)
	if len(in.calls) != 1 || !strings.Contains(in.calls[0], "--method DELETE") {
		t.Fatalf("the Inbox's own discard made gh calls %q, want one DELETE", in.calls)
	}
	sameSide(t, in, cd)
	if cd.outcomes[0]["event"] != "review_discarded" {
		t.Errorf("outcome = %v, want review_discarded", cd.outcomes)
	}
	r.waitState("home", card.ID, "answered", "chat")
}

func TestAnsweringAFindingsCardWritesTheInboxsAnswerAndOutcomesAndRunsNoGh(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "fd-1", needFindings("fd-1", "2026-11-20T10:00:00Z"))
	r.item("s-home", "fd-1", needFindings("fd-1", "2026-11-20T10:00:00Z"))
	r.start()
	card := r.waitLogged("home", 1)[0]

	req := inbox.FindingsRequest{Cards: []inbox.CardDecision{
		{ID: "c1", Decision: "edited", Proposal: &inbox.Proposal{Kind: "diff", Content: "my own diff"}},
		{ID: "c2", Decision: "approved"},
		{ID: "c3", Decision: "rejected"},
	}}
	in, cd, rec := r.twins(t, g, "fd-1",
		func() error { return r.in.AnswerFindings("s-work", "fd-1", req) },
		func() *httptest.ResponseRecorder { return r.post("home", card.ID, req) }, 3)
	sameSide(t, in, cd)
	if len(cd.calls) != 0 {
		t.Errorf("answering findings ran gh: %q", cd.calls)
	}
	if !strings.Contains(rec.Body.String(), `"answered":"fd-1"`) {
		t.Errorf("answer body = %s, want {\"answered\":\"fd-1\"}", rec.Body)
	}
	r.waitState("home", card.ID, "answered", "chat")
}

func TestACardWhoseItemWasReplacedIsRefusedWith409AndWritesNothing(t *testing.T) {
	const created = "2026-11-20T10:00:00Z"
	for _, tc := range []struct {
		name    string
		first   map[string]any
		replace map[string]any
		body    any
	}{
		{"review with a new created", needReview("it-1", created, "sum", 11), needReview("it-1", "2026-11-22T09:00:00Z", "sum", 11), map[string]any{"event": "APPROVE"}},
		{"review with another review", needReview("it-1", created, "sum", 11), needReview("it-1", created, "sum", 99), map[string]any{"event": "APPROVE"}},
		{"review discard with another summary", needReview("it-1", created, "sum", 11), needReview("it-1", created, "another summary", 11), map[string]any{"discard": true}},
		{"findings with a new created", needFindings("it-1", created), needFindings("it-1", "2026-11-22T09:00:00Z"), allApproved()},
		{"findings with a changed proposal", needFindings("it-1", created), needFindings("it-1", created, findingCard("c1", "diff"), findingCard("c2", ""), withContent(findingCard("c3", "reply"), "a different reply")), allApproved()},
		{"findings with other cards", needFindings("it-1", created), needFindings("it-1", created, findingCard("c1", "diff"), findingCard("c2", ""), findingCard("c3", "reply"), findingCard("c4", "")), allApproved()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newFakeGH(t)
			r := newNeedRig(t)
			r.item("s-work", "it-1", tc.first)
			r.start()
			card := r.waitLogged("work", 1)[0]

			r.item("s-work", "it-1", tc.replace)
			r.in.Refresh()
			rec := r.post("work", card.ID, tc.body)
			if rec.Code != http.StatusConflict {
				t.Fatalf("POST for a replaced item = %d %s, want 409", rec.Code, rec.Body)
			}
			if _, ok := r.answerFile("s-work", "it-1"); ok {
				t.Error("an answer file was written for an item the engineer never saw")
			}
			if calls := g.calls(); len(calls) != 0 {
				t.Errorf("a refused card ran gh: %q", calls)
			}
			holdCards(t, 100*time.Millisecond, func() string {
				if n := len(r.outcomesOf("s-work")); n != 0 {
					return "a refused card wrote an outcome record"
				}
				return ""
			})
		})
	}
}

func withContent(c map[string]any, content string) map[string]any {
	c["proposal"] = map[string]any{"kind": "reply", "content": content}
	return c
}

func allApproved() inbox.FindingsRequest {
	return inbox.FindingsRequest{Cards: []inbox.CardDecision{{ID: "c1", Decision: "approved"}, {ID: "c2", Decision: "approved"}, {ID: "c3", Decision: "approved"}}}
}

func TestOnlyTheFirstAnswerToAReviewOrFindingsItemCountsAndALateOneChangesNothing(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
	r.item("s-work", "rv-2", needReview("rv-2", "2026-11-20T10:01:00Z", "sum", 12))
	r.item("s-work", "fd-1", needFindings("fd-1", "2026-11-20T10:02:00Z"))
	r.item("s-work", "fd-2", needFindings("fd-2", "2026-11-20T10:03:00Z"))
	r.start()
	r.waitLogged("work", 4)
	id := func(item string) string { return r.cardFor("work", item).ID }
	approve := map[string]any{"event": "APPROVE"}
	rejectAll := inbox.FindingsRequest{Cards: []inbox.CardDecision{{ID: "c1", Decision: "rejected"}, {ID: "c2", Decision: "rejected"}, {ID: "c3", Decision: "rejected"}}}

	if rec := r.post("work", id("rv-1"), approve); rec.Code != 200 {
		t.Fatalf("first review tap = %d %s", rec.Code, rec.Body)
	}
	if rec := r.post("work", id("fd-1"), allApproved()); rec.Code != 200 {
		t.Fatalf("first findings tap = %d %s", rec.Code, rec.Body)
	}
	if _, err := r.in.SubmitReview("s-work", "rv-2", inbox.SubmitRequest{Event: "COMMENT"}); err != nil {
		t.Fatal(err)
	}
	if err := r.in.AnswerFindings("s-work", "fd-2", allApproved()); err != nil {
		t.Fatal(err)
	}
	callsBefore := len(g.calls())
	answers := map[string]map[string]any{}
	for _, it := range []string{"rv-1", "rv-2", "fd-1", "fd-2"} {
		answers[it] = r.answerOf("s-work", it)
	}
	waitFor(t, "the first answers' records written", func() bool { return len(r.outcomesOf("s-work")) >= 8 })
	outcomeCount := len(r.outcomesOf("s-work"))

	for _, tc := range []struct {
		name, item string
		body       any
	}{
		{"a second tap on a review card", "rv-1", map[string]any{"event": "REQUEST_CHANGES"}},
		{"a tap on a review the Inbox answered", "rv-2", approve},
		{"a second tap on a findings card", "fd-1", rejectAll},
		{"a tap on findings the Inbox answered", "fd-2", rejectAll},
	} {
		rec := r.post("work", id(tc.item), tc.body)
		if rec.Code != http.StatusConflict || errorOf(rec) != "item "+tc.item+" is already answered" {
			t.Errorf("%s = %d %s, want 409 \"item %s is already answered\"", tc.name, rec.Code, rec.Body, tc.item)
		}
		if !reflect.DeepEqual(r.answerOf("s-work", tc.item), answers[tc.item]) {
			t.Errorf("%s changed the answer file", tc.name)
		}
	}
	if calls := g.calls(); len(calls) != callsBefore {
		t.Errorf("a late answer ran gh: %q", calls[callsBefore:])
	}
	holdCards(t, 100*time.Millisecond, func() string {
		if n := len(r.outcomesOf("s-work")); n != outcomeCount {
			return "a late answer wrote an outcome record"
		}
		return ""
	})
}

func TestAReviewOrFindingsItemAnsweredOrRemovedInTheInboxSettlesItsCard(t *testing.T) {
	for _, tc := range []struct {
		name         string
		item         func() map[string]any
		act          func(t *testing.T, r *needRig, card string)
		state, where string
	}{
		{"a review submitted in the Inbox", func() map[string]any { return needReview("it-1", "2026-11-20T10:00:00Z", "s", 11) }, func(t *testing.T, r *needRig, _ string) {
			if _, err := r.in.SubmitReview("s-work", "it-1", inbox.SubmitRequest{Event: "COMMENT"}); err != nil {
				t.Fatal(err)
			}
		}, "answered", "inbox"},
		{"a review discarded in the Inbox", func() map[string]any { return needReview("it-1", "2026-11-20T10:00:00Z", "s", 11) }, func(t *testing.T, r *needRig, _ string) {
			if _, err := r.in.DiscardReview("s-work", "it-1"); err != nil {
				t.Fatal(err)
			}
		}, "answered", "inbox"},
		{"a review answered through the card", func() map[string]any { return needReview("it-1", "2026-11-20T10:00:00Z", "s", 11) }, func(t *testing.T, r *needRig, card string) {
			if rec := r.post("work", card, map[string]any{"event": "COMMENT"}); rec.Code != 200 {
				t.Fatalf("POST = %d %s", rec.Code, rec.Body)
			}
		}, "answered", "chat"},
		{"a review removed in the Inbox", func() map[string]any { return needReview("it-1", "2026-11-20T10:00:00Z", "s", 11) }, func(t *testing.T, r *needRig, _ string) {
			if _, err := r.in.RemoveItem("s-work", "it-1"); err != nil {
				t.Fatal(err)
			}
		}, "removed", ""},
		{"findings answered in the Inbox", func() map[string]any { return needFindings("it-1", "2026-11-20T10:00:00Z") }, func(t *testing.T, r *needRig, _ string) {
			if err := r.in.AnswerFindings("s-work", "it-1", allApproved()); err != nil {
				t.Fatal(err)
			}
		}, "answered", "inbox"},
		{"findings answered through the card", func() map[string]any { return needFindings("it-1", "2026-11-20T10:00:00Z") }, func(t *testing.T, r *needRig, card string) {
			if rec := r.post("work", card, allApproved()); rec.Code != 200 {
				t.Fatalf("POST = %d %s", rec.Code, rec.Body)
			}
		}, "answered", "chat"},
		{"findings removed in the Inbox", func() map[string]any { return needFindings("it-1", "2026-11-20T10:00:00Z") }, func(t *testing.T, r *needRig, _ string) {
			if _, err := r.in.RemoveItem("s-work", "it-1"); err != nil {
				t.Fatal(err)
			}
		}, "removed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newFakeGH(t)
			r := newNeedRig(t)
			r.item("s-work", "it-1", tc.item())
			r.start()
			card := r.waitLogged("work", 1)[0]
			tc.act(t, r, card.ID)
			r.waitState("work", card.ID, tc.state, tc.where)
		})
	}
}

func TestACardRefusesABadReviewEventOrBadFindingDecisionsWith400AndTheInboxsMessage(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
	r.item("s-work", "fd-1", needFindings("fd-1", "2026-11-20T10:01:00Z"))
	r.start()
	r.waitLogged("work", 2)
	review, findings := r.cardFor("work", "rv-1").ID, r.cardFor("work", "fd-1").ID
	cards := func(ds ...inbox.CardDecision) inbox.FindingsRequest { return inbox.FindingsRequest{Cards: ds} }

	for _, tc := range []struct {
		name, card, item string
		body             any
		msg              string
	}{
		{"an unknown review event", review, "rv-1", map[string]any{"event": "MERGE"}, "event must be COMMENT, APPROVE or REQUEST_CHANGES"},
		{"a decision outside approved, edited and rejected", findings, "fd-1", cards(inbox.CardDecision{ID: "c1", Decision: "maybe"}, inbox.CardDecision{ID: "c2", Decision: "approved"}, inbox.CardDecision{ID: "c3", Decision: "approved"}), `card c1: "maybe" is not approved, edited or rejected`},
		{"a finding card the item lacks", findings, "fd-1", cards(inbox.CardDecision{ID: "zz", Decision: "approved"}), `the item has no card "zz"`},
		{"a partial set of decisions", findings, "fd-1", cards(inbox.CardDecision{ID: "c1", Decision: "approved"}, inbox.CardDecision{ID: "c3", Decision: "approved"}), "card c2 has no decision"},
		{"an edit with no proposal", findings, "fd-1", cards(inbox.CardDecision{ID: "c1", Decision: "edited"}, inbox.CardDecision{ID: "c2", Decision: "approved"}, inbox.CardDecision{ID: "c3", Decision: "approved"}), "card c1 is edited, so it needs a proposal with kind diff or reply and some content"},
	} {
		rec := r.post("work", tc.card, tc.body)
		if rec.Code != http.StatusBadRequest || errorOf(rec) != tc.msg {
			t.Errorf("%s = %d %s, want 400 %q", tc.name, rec.Code, rec.Body, tc.msg)
		}
		if _, ok := r.answerFile("s-work", tc.item); ok {
			t.Errorf("%s wrote an answer file", tc.name)
		}
	}
	if calls := g.calls(); len(calls) != 0 {
		t.Errorf("a refused review ran gh: %q", calls)
	}
	if c := r.served("work")[0]; c.Card.State != "open" {
		t.Errorf("card state = %q after refused answers, want open", c.Card.State)
	}
}

func TestATapOnAReviewWhoseActionIsStillRunningAnswers409AndRunsNothingMore(t *testing.T) {
	g := newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
	r.start()
	card := r.waitLogged("work", 1)[0]

	g.put("hold", "")
	t.Cleanup(func() { g.put("release", "") })
	done := make(chan error, 1)
	go func() {
		_, err := r.in.SubmitReview("s-work", "rv-1", inbox.SubmitRequest{Event: "COMMENT"})
		done <- err
	}()
	waitFor(t, "the Inbox's submit reaching gh", func() bool { return len(g.calls()) == 1 })

	rec := r.post("work", card.ID, map[string]any{"event": "APPROVE"})
	if rec.Code != http.StatusConflict || errorOf(rec) != inbox.ErrBusy.Error() {
		t.Errorf("a tap while the action runs = %d %s, want 409 %q", rec.Code, rec.Body, inbox.ErrBusy)
	}
	if n := len(g.calls()); n != 1 {
		t.Errorf("a busy tap ran gh again: %q", g.calls())
	}
	g.put("release", "")
	if err := <-done; err != nil {
		t.Fatalf("the Inbox's submit: %v", err)
	}
}

func TestAGhFailureAnswersTheCardWithTheStatusTheInboxsSubmitRouteReturnsAndLeavesTheCardOpen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, g *fakeGH)
		status int
	}{
		{"gh fails", func(t *testing.T, g *fakeGH) { g.put("fail", "gh: boom (HTTP 500)") }, http.StatusBadGateway},
		{"gh is not on PATH", func(t *testing.T, _ *fakeGH) { t.Setenv("PATH", t.TempDir()) }, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newFakeGH(t)
			r := newNeedRig(t)
			r.item("s-work", "rv-1", needReview("rv-1", "2026-11-20T10:00:00Z", "sum", 11))
			r.start()
			card := r.waitLogged("work", 1)[0]
			tc.setup(t, g)

			inboxMux := http.NewServeMux()
			r.in.Routes(inboxMux)
			want := httptest.NewRecorder()
			inboxMux.ServeHTTP(want, httptest.NewRequest("POST", "/api/inbox/s-work/rv-1/submit", strings.NewReader(`{"event":"APPROVE"}`)))
			if want.Code != tc.status {
				t.Fatalf("the Inbox's submit route = %d %s, want %d: the test's premise", want.Code, want.Body, tc.status)
			}
			rec := r.post("work", card.ID, map[string]any{"event": "APPROVE"})
			if rec.Code != tc.status || errorOf(rec) != errorOf(want) {
				t.Errorf("the card's tap = %d %s, want the Inbox's %d %s", rec.Code, rec.Body, want.Code, want.Body)
			}
			if _, ok := r.answerFile("s-work", "rv-1"); ok {
				t.Error("a failed gh call wrote an answer file")
			}
			if c := r.served("work")[0]; c.Card.State != "open" {
				t.Errorf("card state = %q after a gh failure, want open", c.Card.State)
			}
		})
	}
}

// answerOnWrite runs fn when the handler writes its status, which is after the tap's checks and before the handler returns.
type answerOnWrite struct {
	*httptest.ResponseRecorder
	fn func()
}

func (w *answerOnWrite) WriteHeader(code int) {
	if w.fn != nil {
		w.fn()
		w.fn = nil
	}
	w.ResponseRecorder.WriteHeader(code)
}

func TestAFindingsTapRefusedByValidationLeavesAnInboxAnswerThatLandsNextReadingAnsweredInTheInbox(t *testing.T) {
	newFakeGH(t)
	r := newNeedRig(t)
	r.item("s-work", "fd-1", needFindings("fd-1", "2026-11-20T10:00:00Z"))
	r.start()
	card := r.waitLogged("work", 1)[0]

	partial := inbox.FindingsRequest{Cards: []inbox.CardDecision{{ID: "c1", Decision: "approved"}}}
	b, _ := json.Marshal(partial)
	w := &answerOnWrite{ResponseRecorder: httptest.NewRecorder(), fn: func() {
		if err := r.in.AnswerFindings("s-work", "fd-1", allApproved()); err != nil {
			t.Errorf("the Inbox's answer: %v", err)
		}
	}}
	r.mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/chat/work/need-cards/"+card.ID+"/answer", strings.NewReader(string(b))))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("the partial tap = %d %s, want 400", w.Code, w.Body)
	}
	r.waitState("work", card.ID, "answered", "inbox")
}

// itemCall is one answer the launching station sent to an item on another station.
type itemCall struct {
	Station, Session, Item, Action string
	Body                           []byte
}

type itemRig struct {
	*farRig
	mu    sync.Mutex
	calls []itemCall
	reply []byte
	err   error
}

// newItemRig is newFarRig with the seam that answers an item of a ship another station runs.
func newItemRig(t *testing.T) *itemRig {
	t.Helper()
	r := &itemRig{farRig: newFarRig(t), reply: []byte(`{"answered":"x"}`)}
	base := r.chat
	r.chat = func(s *Service) {
		base(s)
		s.AnswerCrossedItem = func(_ context.Context, station, session, item, action string, body []byte) ([]byte, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.calls = append(r.calls, itemCall{station, session, item, action, slices.Clone(body)})
			return r.reply, r.err
		}
	}
	return r
}

func (r *itemRig) answers(reply string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reply, r.err = []byte(reply), err
}

func (r *itemRig) itemCalls() []itemCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// asRelayed is an item as the relay lists it: the station's own item with its ship and station added.
func asRelayed(t *testing.T, session string, item map[string]any) json.RawMessage {
	t.Helper()
	m := maps.Clone(item)
	m["session"], m["name"], m["station"], m["fleet"] = session, session, thereStation, "home"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// holding is the station with the crossed ships and the whole list of their items.
func holding(ship []ships.Ship, items ...json.RawMessage) CrossedStation {
	s := studio(ship...)
	s.Items, s.ItemsWhole = items, true
	return s
}

// gull is a crossed ship that fleet work launched, at work so that no stop of it has a card.
func gull(session string) ships.Ship { return resumed(farNeed(session, "stop", "t-0")) }

func (r *itemRig) itemCard(fleet, item string) needEntry {
	r.t.Helper()
	var got needEntry
	waitFor(r.t, "a card in "+fleet+" for item "+item, func() bool {
		for _, c := range r.served(fleet) {
			if c.Card.Item == item && c.Card.Station == thereStation {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("body %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestACrossedShipsItemsEachPostOneCardInItsLaunchingFleet(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	list := holding([]ships.Ship{gull("far-gull")},
		asRelayed(t, "far-gull", oneQuestion("q-1", createdA)),
		asRelayed(t, "far-gull", needReview("rv-1", createdA, "the summary", 11)),
		asRelayed(t, "far-gull", needFindings("fd-1", createdA)))
	r.setStations(list)
	r.start()

	for item, kind := range map[string]struct{ kind, field string }{
		"q-1": {"question", `"questions"`}, "rv-1": {"review", reviewURL}, "fd-1": {"findings", `"proposal"`},
	} {
		c := r.itemCard("work", item)
		if c.Card.Ship != "far-gull" || c.Card.ItemKind != kind.kind || c.Card.State != NeedOpen {
			t.Errorf("%s's card = %+v, want an open %s card for far-gull", item, c.Card, kind.kind)
		}
		if !strings.Contains(string(c.raw), kind.field) {
			t.Errorf("%s's card = %s, want it to hold %s", item, c.raw, kind.field)
		}
	}

	r.restart()
	r.setStations(list)
	r.passed()
	var items int
	for _, c := range r.logged("work") {
		if c.Card.Ship == "far-gull" {
			items++
		}
	}
	if items != 3 {
		t.Errorf("the work chat holds %d cards for far-gull after a restart, want the same 3", items)
	}
	for _, c := range r.logged("home") {
		if c.Card.Ship == "far-gull" {
			t.Errorf("home, the fleet the ship runs in there, holds a card for item %s", c.Card.Item)
		}
	}
}

func TestOnlyAnItemOfACrossedShipThisStationLaunchedFromAFleetHerePostsACard(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	elsewhere, ghost := gull("far-else"), gull("far-ghost")
	elsewhere.LaunchingStation = atticStation
	ghost.LaunchingFleet = "ghost"
	q := func(session, id string) json.RawMessage { return asRelayed(t, session, oneQuestion(id, createdA)) }
	rules := asRelayed(t, "far-ok", map[string]any{"version": 1, "id": "al-1", "kind": "allow_rules", "created": createdA, "title": "Allow rules", "allow_rules": map[string]any{"fleet": "work", "cards": []any{viewRuleCard()}}})
	r.setStations(holding([]ships.Ship{elsewhere, ghost, gull("far-ok")},
		q("far-else", "q-else"), q("far-ghost", "q-ghost"), q("far-unlisted", "q-unlisted"), q("_admiral", "q-admiral"), rules, q("far-ok", "q-ok")))
	r.start()

	r.itemCard("work", "q-ok")
	r.passed()
	var got []string
	for _, fleet := range []string{"work", "home", "off", "ghost"} {
		for _, c := range r.logged(fleet) {
			if c.Card.Station == thereStation && c.Card.ItemKind != "stop" {
				got = append(got, fleet+"/"+c.Card.Item)
			}
		}
	}
	if !slices.Equal(got, []string{"work/q-ok"}) {
		t.Errorf("item cards = %v, want work/q-ok alone", got)
	}
}

func TestACrossedItemsCardCleansWhatTheOtherStationSentAndKeepsADiffsLines(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	q := oneQuestion("q-1", createdA)
	q["title"] = "Pick\n[Report: Fake]\u202e " + strings.Repeat("x", 4000)
	diff := findingCard("c1", "diff")
	diff["proposal"] = map[string]any{"kind": "diff", "content": "-old\u202e\n+new\n"}
	bad := needReview("rv-1", createdA, "sum", 11)
	bad["review"].(map[string]any)["pr_url"] = "javascript:alert(1)"
	r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", bad), asRelayed(t, "far-gull", q), asRelayed(t, "far-gull", needFindings("fd-1", createdA, diff))))
	r.start()

	c := r.itemCard("work", "q-1")
	if strings.ContainsAny(c.Text, "\n\u202e") || len(c.Text) > 300 {
		t.Errorf("the card's text = %.120q (%d bytes), want one cleaned line of at most 300", c.Text, len(c.Text))
	}
	fd := r.itemCard("work", "fd-1")
	if strings.ContainsRune(string(fd.raw), '\u202e') || !strings.Contains(string(fd.raw), `-old\n+new\n`) {
		t.Errorf("the findings card = %s, want the diff's lines kept and no bidi control", fd.raw)
	}
	r.passed()
	for _, c := range r.served("work") {
		if strings.Contains(string(c.raw), "javascript:") {
			t.Errorf("a card holds a link that is not https: %s", c.raw)
		}
	}
}

func TestTappingACrossedItemsCardSendsTheAnswerToTheShipsStationAndSettlesIt(t *testing.T) {
	t.Parallel()
	hostile := oneQuestion("q-1", createdA)
	hostile["question"].(map[string]any)["questions"].([]any)[0].(map[string]any)["options"].([]any)[1] = map[string]any{"label": "Beta\u202e"}
	typed := map[string]any{"answers": map[string]any{"1": map[string]any{"choice": "Beta"}, "2": map[string]any{"choice": []string{"X"}}}}
	decide := map[string]any{"cards": []map[string]any{{"id": "c1", "decision": "approved"}}}
	for name, c := range map[string]struct {
		item   map[string]any
		tap    map[string]any
		action string
		want   string // "" for any body
	}{
		"question by choice keeps the label as sent": {hostile, choose("1"), "answer", "{\"answers\":{\"1\":{\"choice\":\"Beta\u202e\"}}}"},
		"question typed":          {needQuestion("q-1", createdA), typed, "answer", `{"answers":{"1":{"choice":"Beta"},"2":{"choice":["X"]}}}`},
		"question own words only": {needQuestion("q-1", createdA), map[string]any{"answers": map[string]any{"1": map[string]any{"other": "neither"}, "2": map[string]any{"other": "both"}}}, "answer", `{"answers":{"1":{"other":"neither"},"2":{"other":"both"}}}`},
		"review by choice":        {needReview("q-1", createdA, "sum", 11), choose("COMMENT"), "submit", `{"event":"COMMENT"}`},
		"review discarded":        {needReview("q-1", createdA, "sum", 11), choose("discard"), "discard", ""},
		"findings":                {needFindings("q-1", createdA), decide, "findings", `{"cards":[{"id":"c1","decision":"approved"}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newItemRig(t)
			r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", c.item)))
			r.start()
			card := r.itemCard("work", "q-1")
			r.answers(`{"answered":"q-1","action":"COMMENT","invalid_target":true}`, nil)

			rec := r.post("work", card.ID, c.tap)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"answered":"q-1"`) {
				t.Fatalf("answer = %d %s, want 200 answered q-1", rec.Code, rec.Body)
			}
			if c.item["kind"] == "review" && (!strings.Contains(rec.Body.String(), `"action":"COMMENT"`) || !strings.Contains(rec.Body.String(), `"invalid_target":true`)) {
				t.Errorf("answer = %s, want the other station's action and invalid_target", rec.Body)
			}
			calls := r.itemCalls()
			if len(calls) != 1 || calls[0].Station != thereStation || calls[0].Session != "far-gull" || calls[0].Item != "q-1" || calls[0].Action != c.action {
				t.Fatalf("sent %+v, want one %s for far-gull's q-1 on %s", calls, c.action, thereStation)
			}
			if c.want != "" {
				sameJSON(t, calls[0].Body, c.want)
			}
			r.waitState("work", card.ID, "answered", "chat")
		})
	}
}

// shown is every option label and recommendation in a card as served.
func shown(t *testing.T, card needEntry) (labels, recommended []string) {
	t.Helper()
	var tree any
	if err := json.Unmarshal(card.raw, &tree); err != nil {
		t.Fatal(err)
	}
	var walk func(string, any)
	walk = func(key string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				walk(k, v[k])
			}
		case []any:
			for _, x := range v {
				walk(key, x)
			}
		case string:
			switch key {
			case "label":
				labels = append(labels, v)
			case "recommended":
				recommended = append(recommended, v)
			}
		}
	}
	walk("", tree)
	return labels, recommended
}

func labeled(first, second string) map[string]any {
	q := oneQuestion("q-1", createdA)
	one := q["question"].(map[string]any)["questions"].([]any)[0].(map[string]any)
	one["options"] = []any{map[string]any{"label": first}, map[string]any{"label": second}}
	one["recommended"] = first
	return q
}

func typedChoice(label string) map[string]any {
	return map[string]any{"answers": map[string]any{"1": map[string]any{"choice": label}}}
}

func sentChoice(label string) string {
	b, _ := json.Marshal(typedChoice(label))
	return string(b)
}

func TestALongLabelIsCutOnACrossedCardAndATapStillSendsItWhole(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 4000)
	r := newItemRig(t)
	r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", labeled(long, "Beta"))))
	r.start()
	card := r.itemCard("work", "q-1")
	labels, recommended := shown(t, card)
	if len(labels) != 2 || len(labels[0]) > 1100 || len(recommended) != 1 || recommended[0] != labels[0] {
		t.Fatalf("labels of %d bytes and %d recommendations, want the long one cut and still recommended", len(strings.Join(labels, "")), len(recommended))
	}
	if rec := r.post("work", card.ID, typedChoice(labels[0])); rec.Code != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", rec.Code, rec.Body)
	}
	calls := r.itemCalls()
	if len(calls) != 1 {
		t.Fatalf("sent %d answers, want one", len(calls))
	}
	sameJSON(t, calls[0].Body, sentChoice(long))
}

func TestATapNamingALabelTwoOptionsWereCutToSendsNothing(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 4000)
	r := newItemRig(t)
	r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", labeled(long+" one", long+" two"))))
	r.start()
	card := r.itemCard("work", "q-1")
	labels, _ := shown(t, card)
	rec := r.post("work", card.ID, typedChoice(labels[1]))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Inbox") || len(r.itemCalls()) != 0 {
		t.Fatalf("answer = %d %.200s with %d sent, want 400 pointing at the Inbox and nothing sent", rec.Code, rec.Body, len(r.itemCalls()))
	}
	r.waitState("work", card.ID, NeedOpen, "")
	// By its place in the list the option is still known.
	if rec := r.post("work", card.ID, choose("1")); rec.Code != http.StatusOK {
		t.Fatalf("choice 1 = %d %.200s, want 200", rec.Code, rec.Body)
	}
	sameJSON(t, r.itemCalls()[0].Body, sentChoice(long+" two"))
}

func TestAnItemWithAnIDNoStationGivesAnItemPostsNoCard(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	var items []json.RawMessage
	for _, id := range []string{"../x", "q\u202e1", strings.Repeat("a", 65), "q-ok"} {
		items = append(items, asRelayed(t, "far-gull", oneQuestion(id, createdA)))
	}
	r.setStations(holding([]ships.Ship{gull("far-gull")}, items...))
	r.start()
	r.itemCard("work", "q-ok")
	r.passed()
	if got := r.logged("work"); len(got) != 1 {
		t.Errorf("the work chat holds %d need cards, want only q-ok's", len(got))
	}
}

func TestACrossedItemAnswerThatFailsLeavesTheCardOpenAndIsNotSentAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err    error
		status int // 0 for any refusal
		says   string
	}{
		"offline":          {errors.New("Studio is offline"), 0, "Studio is offline"},
		"timeout":          {errors.New("Studio did not answer in time"), 0, "Studio did not answer in time"},
		"refusal":          {errors.New("Studio: choice is not one of the options"), 0, "Studio: choice is not one of the options"},
		"already answered": {fmt.Errorf("Studio: item q-1 is already answered: %w", ErrItemAnswered), http.StatusConflict, "already answered"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newItemRig(t)
			r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", oneQuestion("q-1", createdA))))
			r.start()
			card := r.itemCard("work", "q-1")
			r.answers("", c.err)

			rec := r.post("work", card.ID, choose("1"))
			if rec.Code < 400 || c.status != 0 && rec.Code != c.status || !strings.Contains(rec.Body.String(), c.says) {
				t.Errorf("answer = %d %s, want a refusal (status %d) saying %q", rec.Code, rec.Body, c.status, c.says)
			}
			r.passed()
			r.waitState("work", card.ID, NeedOpen, "")
			if n := len(r.itemCalls()); n != 1 {
				t.Errorf("the answer was sent %d times, want once", n)
			}

			r.answers(`{"answered":"q-1"}`, nil)
			if rec := r.post("work", card.ID, choose("1")); rec.Code != http.StatusOK {
				t.Errorf("a second tap after the failure = %d %s, want 200", rec.Code, rec.Body)
			}
		})
	}
}

func TestATapOnACrossedCardWhoseItemHasChangedSendsNothing(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	ship := []ships.Ship{gull("far-gull")}
	r.setStations(holding(ship, asRelayed(t, "far-gull", needReview("rv-1", createdA, "first", 11))))
	r.start()
	card := r.itemCard("work", "rv-1")

	r.setStations(holding(ship, asRelayed(t, "far-gull", needReview("rv-1", createdA, "second", 12))))
	r.passed()
	rec := r.post("work", card.ID, choose("COMMENT"))
	if rec.Code != http.StatusConflict || len(r.itemCalls()) != 0 {
		t.Errorf("answer = %d %s with %d sent, want 409 and nothing sent", rec.Code, rec.Body, len(r.itemCalls()))
	}
}

func TestACrossedItemsCardSettlesOnlyWhenItsStationsWholeListDropsTheItem(t *testing.T) {
	t.Parallel()
	ship := []ships.Ship{gull("far-gull")}
	partial := studio(ship...) // ships whole, items not listed on this connection
	offline := notWhole(ship...)
	for name, away := range map[string]CrossedStation{"items not listed": partial, "offline": offline} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newItemRig(t)
			r.setStations(holding(ship, asRelayed(t, "far-gull", oneQuestion("q-1", createdA))))
			r.start()
			card := r.itemCard("work", "q-1")

			r.setStations(away)
			r.passed()
			r.restart()
			r.passed()
			r.waitState("work", card.ID, NeedOpen, "")

			r.setStations(holding(ship))
			r.waitState("work", card.ID, NeedMovedOn, "")
		})
	}
}

func TestACrossedItemsCardMovesOnWhenItsStationIsRemoved(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	r.setStations(holding([]ships.Ship{gull("far-gull")}, asRelayed(t, "far-gull", oneQuestion("q-1", createdA))))
	r.start()
	card := r.itemCard("work", "q-1")

	r.setStations()
	r.waitState("work", card.ID, NeedMovedOn, "")
}

func TestALocalItemAndACrossedItemOfOneSessionKeepSeparateCards(t *testing.T) {
	t.Parallel()
	r := newItemRig(t)
	r.item("s-work", "q-1", oneQuestion("q-1", createdA))
	r.setStations(holding([]ships.Ship{gull("s-work")}, asRelayed(t, "s-work", oneQuestion("q-1", createdA))))
	r.start()

	far := r.itemCard("work", "q-1")
	var near needEntry
	waitFor(t, "a card for the local item", func() bool {
		for _, c := range r.served("work") {
			if c.Card.Item == "q-1" && c.Card.Station == "" {
				near = c
				return true
			}
		}
		return false
	})
	if near.ID == far.ID {
		t.Fatalf("both items' cards have the id %s", near.ID)
	}

	if rec := r.post("work", near.ID, choose("1")); rec.Code != http.StatusOK {
		t.Fatalf("the local tap = %d %s, want 200", rec.Code, rec.Body)
	}
	r.waitState("work", near.ID, "answered", "chat")
	r.passed()
	r.waitState("work", far.ID, NeedOpen, "")
	if n := len(r.itemCalls()); n != 0 {
		t.Errorf("the local tap was sent to the other station %d times", n)
	}
}

func TestTheRunningStationPostsNoCardForACrossedShipsItemOnlyWhenItStandsBack(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		standsBack string // the session it stands back for
		work, off  int
	}{
		"the launching station posts them":           {"s-work", 0, 1},
		"the launching station is not known to":      {"", 3, 1},
		"it stands back for another ship than these": {"s-off", 3, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newNeedRig(t)
			r.chat = func(s *Service) { s.StandsBack = func(session string) bool { return session == c.standsBack } }
			r.item("s-work", "q-1", oneQuestion("q-1", createdA))
			r.item("s-work", "rv-1", needReview("rv-1", createdA, "sum", 11))
			r.item("s-work", "fd-1", needFindings("fd-1", createdA))
			r.item("s-off", "q-2", oneQuestion("q-2", createdA))
			r.start()

			// A pass posts s-home first, so only a second later item shows a whole pass over the other four is done.
			for i, id := range []string{"q-9", "q-10"} {
				r.item("s-home", id, oneQuestion(id, createdA))
				r.in.Refresh()
				r.waitLogged("home", i+1)
			}
			for fleet, want := range map[string]int{"work": c.work, "off": c.off} {
				if n := len(r.logged(fleet)); n != want {
					t.Errorf("the %s chat holds %d need cards, want %d", fleet, n, want)
				}
			}
		})
	}
}

// The running station's wiring: it stands back only while its own list goes out whole.
func TestTheRunningStationPostsACrossedShipsCardWhileItsListDoesNotGoOutWhole(t *testing.T) {
	t.Parallel()
	r := newNeedRig(t)
	r.chat = func(s *Service) {
		s.StandsBack = func(session string) bool { return session == "s-work" && r.in.StationListWhole() }
	}
	var fill atomic.Pointer[[]inbox.Item]
	r.wire = func(in *inbox.Service) {
		in.ChatQuestions = func() []inbox.Item {
			if p := fill.Load(); p != nil {
				return *p
			}
			return nil
		}
	}
	over := make([]inbox.Item, inbox.MaxStationItems+1)
	for i := range over {
		id := "f" + strconv.Itoa(i)
		raw, _ := json.Marshal(oneQuestion(id, createdA))
		it, err := inbox.ParseItem(raw, "_chat-work", id)
		if err != nil {
			t.Fatal(err)
		}
		over[i] = it
	}
	fill.Store(&over)
	// A pass posts s-home first, so only a second later item shows a whole pass over s-work is done.
	sentinels := 0
	passed := func() {
		for range 2 {
			sentinels++
			id := "sentinel-" + strconv.Itoa(sentinels)
			r.item("s-home", id, oneQuestion(id, createdA))
			r.in.Refresh()
			r.waitLogged("home", sentinels)
		}
	}
	r.item("s-work", "q-1", oneQuestion("q-1", createdA))
	r.start()
	card := r.waitLogged("work", 1)[0]

	fill.Store(nil)
	r.in.Changed()
	r.item("s-work", "q-2", oneQuestion("q-2", createdA))
	passed()
	if got := r.logged("work"); len(got) != 1 {
		t.Errorf("the work chat holds %d need cards once the list is whole, want only the first", len(got))
	}
	r.waitState("work", card.ID, NeedOpen, "")
}

func TestACardPostedBeforeTheLaunchingStationWasKnownStaysAndSettlesAsUsual(t *testing.T) {
	t.Parallel()
	r := newNeedRig(t)
	var back atomic.Bool
	r.chat = func(s *Service) {
		s.StandsBack = func(session string) bool { return session == "s-work" && back.Load() }
	}
	r.item("s-work", "q-1", oneQuestion("q-1", createdA))
	r.start()
	card := r.waitLogged("work", 1)[0]

	back.Store(true)
	r.svc.InboxChanged()
	// A pass posts s-home first, so only a second later item shows a whole pass over s-work is done.
	for i, id := range []string{"sentinel-1", "sentinel-2"} {
		r.item("s-home", id, oneQuestion(id, createdA))
		r.in.Refresh()
		r.waitLogged("home", i+1)
	}
	r.waitState("work", card.ID, NeedOpen, "")
	if rec := r.post("work", card.ID, choose("1")); rec.Code != http.StatusOK {
		t.Fatalf("the tap = %d %s, want 200", rec.Code, rec.Body)
	}
	r.waitState("work", card.ID, "answered", "chat")
}
