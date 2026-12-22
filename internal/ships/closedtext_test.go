// AdmiralBot's next_prompt, message_ship and wake_ship text is refused when it links something merged or closed.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/moor"
)

const marker = "kraken"

// sendRig is one of the three routes, ready to take text for saltpaw.
type sendRig struct {
	hub  *itemHub
	mux  *http.ServeMux
	path string
	// untouched asserts the route has had no effect; sentOnce that exactly one send took effect.
	untouched, sentOnce func(t *testing.T)
}

type sendTool struct {
	name, answerKey string
	ok              int
	rig             func(t *testing.T) *sendRig
}

var sendTools = []sendTool{
	{"next_prompt", "typed", http.StatusOK, nextSendRig},
	{"message_ship", "ok", http.StatusOK, messageSendRig},
	{"wake_ship", "ship", http.StatusCreated, wakeSendRig},
}

func nextSendRig(t *testing.T) *sendRig {
	m := newMsgRig(t, newNextRig(t))
	m.endTurn(t)
	return &sendRig{hub: seedItems(m.s), mux: m.mux, path: "/next",
		untouched: func(t *testing.T) {
			t.Helper()
			if got := m.screen(t); strings.Contains(got, marker) {
				t.Errorf("pane = %q, want nothing typed", got)
			}
			if got := outcomeLines(t, m.home, "saltpaw", "resumed"); len(got) != 0 {
				t.Errorf("resumed records = %v, want none", got)
			}
			if got := m.answered(t); got != "" {
				t.Errorf("answered stop = %q, want the stop still open", got)
			}
		},
		sentOnce: func(t *testing.T) {
			t.Helper()
			waitUntil(t, "the text at the prompt", func() bool { return strings.Contains(m.screen(t), marker) })
			if got := outcomeLines(t, m.home, "saltpaw", "resumed"); len(got) != 1 {
				t.Errorf("resumed records = %v, want one", got)
			}
		}}
}

func messageSendRig(t *testing.T) *sendRig {
	m := newMsgRig(t, newNextRig(t))
	return &sendRig{hub: seedItems(m.s), mux: m.mux, path: "/admiralbot-messages",
		untouched: func(t *testing.T) {
			t.Helper()
			if got := m.statuses(); got != "" {
				t.Errorf("messages = %q, want none stored", got)
			}
			if got := m.chatPosts(); len(got) != 0 {
				t.Errorf("chat posts = %+v, want none", got)
			}
			m.endTurn(t)
			m.passes()
			if got := m.screen(t); strings.Contains(got, marker) {
				t.Errorf("pane = %q, want nothing typed when the turn ends", got)
			}
			if got := outcomeLines(t, m.home, "saltpaw", "resumed"); len(got) != 0 {
				t.Errorf("resumed records = %v, want none", got)
			}
		},
		sentOnce: func(t *testing.T) {
			t.Helper()
			msgs := m.s.State.AdmiralBotMessages("saltpaw")
			if len(msgs) != 1 || !strings.Contains(msgs[0].Text, marker) {
				t.Errorf("messages = %+v, want the one sent", msgs)
			}
			if got := m.chatPosts(); len(got) != 1 {
				t.Errorf("chat posts = %+v, want one", got)
			}
		}}
}

func wakeSendRig(t *testing.T) *sendRig {
	w := newWakeRig(t, 0)
	w.moored(t, 0)
	mux := http.NewServeMux()
	w.s.Routes(mux)
	hub := seedItems(w.s)
	// The moored ship's own PR and order, which the wake prompt carries and AdmiralBot did not write.
	hub.set("work", "MERGED", wakePR)
	hub.set("work", "CLOSED", "https://github.com/acme/widgets/issues/3")
	return &sendRig{hub: hub, mux: mux, path: "/wake",
		untouched: func(t *testing.T) {
			t.Helper()
			if _, err := os.Stat(filepath.Join(w.home, "moored", "Saltpaw.json")); err != nil {
				t.Errorf("moored record: %v, want the ship still moored", err)
			}
			if _, err := os.Stat(filepath.Join(w.checkout, ".admiral")); err == nil {
				t.Error("a refused wake wrote under .admiral")
			}
			if err := w.s.Host.Sync(context.Background()); err != nil {
				t.Fatal(err)
			}
			for _, sess := range w.s.sessions() {
				if sess.Name == "saltpaw" {
					t.Error("saltpaw has a session, want no wake")
				}
			}
			if got := w.logged(t, "woken"); len(got) != 0 {
				t.Errorf("woken records = %v, want none", got)
			}
		},
		sentOnce: func(t *testing.T) {
			t.Helper()
			argv, _ := w.started(t, 1)
			if !strings.Contains(prompt(argv), marker) {
				t.Errorf("prompt = %q, want the text in it", prompt(argv))
			}
			if got := w.logged(t, "woken"); len(got) != 1 || got[0]["round"] != float64(1) {
				t.Errorf("woken records = %v, want one for round 1", got)
			}
		}}
}

// sendText posts to one of saltpaw's routes, or another session's, as fleet's AdmiralBot, or as the engineer when fleet is "".
func sendText(t *testing.T, mux *http.ServeMux, session, path, fleet, text string, known ...string) launchAnswer {
	t.Helper()
	body := map[string]any{"text": text}
	if len(known) > 0 {
		body["known_closed"] = known
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/ships/"+session+path, strings.NewReader(string(b)))
	if fleet != "" {
		req = req.WithContext(actor.WithFleet(req.Context(), fleet))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	got := launchAnswer{code: rec.Code, raw: rec.Body.String()}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s answered %d %s", path, rec.Code, rec.Body)
	}
	return got
}

func (r *sendRig) bot(t *testing.T, text string, known ...string) launchAnswer {
	t.Helper()
	return sendText(t, r.mux, "saltpaw", r.path, "work", text, known...)
}

func (tool sendTool) wantSent(t *testing.T, got launchAnswer) {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(got.raw), &body); err != nil || got.code != tool.ok || body[tool.answerKey] == nil {
		t.Fatalf("send = %d %s, want %d with %q", got.code, got.raw, tool.ok, tool.answerKey)
	}
}

func wantNotSent(t *testing.T, got launchAnswer, states map[string]string) {
	t.Helper()
	wantRefused(t, got, states)
	msg := strings.ToLower(got.Error)
	for _, want := range []string{"nothing was sent", "correct", "known_closed", "purpose"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal lacks %q, and AdmiralBot reads nothing but this text: %q", want, got.Error)
		}
	}
	if strings.Contains(msg, "launch") {
		t.Errorf("refusal speaks of a launch: %q", got.Error)
	}
}

func TestStaleLinksTextNamingOpenItemsIsSentAfterAskingAboutItsOwnLinksOnly(t *testing.T) {
	t.Parallel()
	for _, tool := range sendTools {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			r := tool.rig(t)

			got := r.bot(t, marker+" "+openItemPR+" "+openItemIssue)

			tool.wantSent(t, got)
			r.sentOnce(t)
			if strings.Contains(got.raw, "unchecked_urls") {
				t.Errorf("answer %s holds unchecked_urls with everything read", got.raw)
			}
			if asked := strings.Join(r.hub.asked(), " "); asked != openItemPR+" "+openItemIssue {
				t.Errorf("GitHub was asked about %q, want the text's two links", asked)
			}
			for _, call := range r.hub.calls {
				if call.fleet != "work" {
					t.Errorf("asked as fleet %q, want work", call.fleet)
				}
			}
		})
	}
}

func TestStaleLinksTextNamingAMergedOrClosedItemIsRefusedAndHasNoEffect(t *testing.T) {
	t.Parallel()
	for _, tool := range sendTools {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			r := tool.rig(t)

			for url, state := range map[string]string{mergedItemPR: "merged", closedItemIssue: "closed", droppedItemPR: "closed"} {
				wantNotSent(t, r.bot(t, marker+" "+url+" then "+openItemPR), map[string]string{url: state})
			}

			r.untouched(t)
		})
	}
}

func TestStaleLinksARefusedTextIsSentWithTheLinksInKnownClosed(t *testing.T) {
	t.Parallel()
	for _, tool := range sendTools {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			r := tool.rig(t)
			text := marker + " " + mergedItemPR + " " + closedItemIssue
			wantNotSent(t, r.bot(t, text), map[string]string{mergedItemPR: "merged", closedItemIssue: "closed"})

			got := r.bot(t, text, mergedItemPR, closedItemIssue)

			tool.wantSent(t, got)
			r.sentOnce(t)
		})
	}
}

func TestStaleLinksTextIsSentListingWhatGitHubCouldNotAnswer(t *testing.T) {
	t.Parallel()
	for _, tool := range sendTools {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			r := tool.rig(t)
			r.hub.err = errors.New("pull request lookup failed: API rate limit exceeded")

			got := r.bot(t, marker+" "+mergedItemPR)

			tool.wantSent(t, got)
			r.sentOnce(t)
			if len(got.Unchecked) != 1 || got.Unchecked[0].URL != mergedItemPR || !strings.Contains(got.Unchecked[0].Reason, "rate limit") {
				t.Errorf("unchecked_urls = %v in %s, want %s with the call's error", got.Unchecked, got.raw, mergedItemPR)
			}
		})
	}
}

func TestStaleLinksAreRefusedBeforeTheShipIsLookedFor(t *testing.T) {
	t.Parallel()
	for _, tool := range []struct{ name, path string }{{"next_prompt", "/next"}, {"message_ship", "/admiralbot-messages"}, {"wake_ship", "/wake"}} {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			f := mooredService(t, nil)
			seedItems(f.s)

			got := sendText(t, f.mux, "nosuchship", tool.path, "work", "see "+mergedItemPR)

			wantNotSent(t, got, map[string]string{mergedItemPR: "merged"})
		})
	}
}

func TestStaleLinksAreNotLookedUpForATextTheRouteRejects(t *testing.T) {
	t.Parallel()
	for _, tool := range []struct{ name, path string }{{"next_prompt", "/next"}, {"message_ship", "/admiralbot-messages"}} {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			f := mooredService(t, nil)
			hub := seedItems(f.s)

			got := sendText(t, f.mux, "nosuchship", tool.path, "work", "/review "+mergedItemPR)

			if got.code != http.StatusBadRequest || hub.count() != 0 {
				t.Errorf("harness command = %d %s with %d GitHub calls, want 400 and none", got.code, got.raw, hub.count())
			}
		})
	}
	t.Run("a message from the engineer", func(t *testing.T) {
		t.Parallel()
		f := mooredService(t, nil)
		hub := seedItems(f.s)

		got := sendText(t, f.mux, "nosuchship", "/admiralbot-messages", "", "see "+mergedItemPR)

		if got.code != http.StatusForbidden || hub.count() != 0 {
			t.Errorf("engineer's message = %d %s with %d GitHub calls, want 403 and none", got.code, got.raw, hub.count())
		}
	})
}

func TestStaleLinksAreFoundInTheMessageTheShipWouldGet(t *testing.T) {
	t.Parallel()
	r := messageSendRig(t)
	hidden := strings.Replace(mergedItemPR, "/pull/", "/pu\u200bll/", 1)

	got := r.bot(t, marker+" "+hidden)

	wantNotSent(t, got, map[string]string{mergedItemPR: "merged"})
	r.untouched(t)
}

func TestStaleLinksRefusalsDoNotCountTowardAShipsMessageLimits(t *testing.T) {
	t.Parallel()
	r := messageSendRig(t)
	for range messageLimit {
		wantNotSent(t, r.bot(t, "see "+mergedItemPR), map[string]string{mergedItemPR: "merged"})
	}

	got := r.bot(t, marker)

	if got.code != http.StatusOK {
		t.Fatalf("send after %d refusals = %d %s, want 200", messageLimit, got.code, got.raw)
	}
	r.sentOnce(t)
}

func TestStaleLinksOverTheLookupLimitAreReportedWithoutSpeakingOfALaunch(t *testing.T) {
	t.Parallel()
	r := messageSendRig(t)
	urls, _ := numbered(101)
	r.hub.set("work", "OPEN", urls...)

	got := r.bot(t, strings.Join(urls, " "))

	if got.code != http.StatusOK || len(got.Unchecked) != 1 {
		t.Fatalf("send = %d %s, want 200 with the one link over the limit unchecked", got.code, got.raw)
	}
	if reason := got.Unchecked[0].Reason; !strings.Contains(reason, "100") || strings.Contains(reason, "launch") {
		t.Errorf("reason = %q, want the limit, worded for a message too", reason)
	}
}

func TestStaleLinksInTheEngineersOwnPromptAndWakeAreNotLookedUp(t *testing.T) {
	t.Parallel()
	for _, tool := range []sendTool{sendTools[0], sendTools[2]} {
		t.Run(tool.name, func(t *testing.T) {
			t.Parallel()
			r := tool.rig(t)

			got := sendText(t, r.mux, "saltpaw", r.path, "", marker+" "+mergedItemPR, closedItemIssue)

			tool.wantSent(t, got)
			r.sentOnce(t)
			if n := r.hub.count(); n != 0 || strings.Contains(got.raw, "unchecked_urls") {
				t.Errorf("GitHub calls = %d, answer %s, want no lookup", n, got.raw)
			}
		})
	}
}

func TestStaleLinksInAnAutomaticWakesFeedbackDoNotStopIt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 3)
	r.moored(t, 1)
	hub := seedItems(r.s)

	_, lerr := r.s.FeedbackRound(context.Background(), "saltpaw", wakePR, "rebase on "+mergedItemPR, moor.WakeState{})

	if lerr != nil {
		t.Fatalf("FeedbackRound = %v", lerr)
	}
	r.started(t, 1)
	if got := r.logged(t, "woken"); len(got) != 1 || got[0]["by"] != "feedback" {
		t.Errorf("woken records = %v, want one by feedback", got)
	}
	if n := hub.count(); n != 0 {
		t.Errorf("GitHub calls = %d, want none", n)
	}
}
