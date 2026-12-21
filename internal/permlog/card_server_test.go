package permlog_test

// A card's answer over the ui-server is matched to its prompt by request id, whoever the log says answered.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

func serverPrompts(ids ...string) []permlog.Event {
	evs := []permlog.Event{{Ev: "launch", At: at("00"), Harness: "copilot"}}
	for i, id := range ids {
		evs = append(evs, permlog.Event{Ev: "ask", At: at("0" + string(rune('1'+i))), ID: id, Call: &permlog.Call{Tool: "bash", Kind: "shell", Command: "ls"}})
	}
	return evs
}

func TestACardWithARequestIdAnswersItsPromptWhoeverTheLogSaysAnswered(t *testing.T) {
	for _, order := range []string{"card after the answer", "card before the answer"} {
		t.Run(order, func(t *testing.T) {
			evs := serverPrompts("req-1", "req-2")
			card := permlog.Event{Ev: "card", At: at("10"), ID: "req-2", Answer: permlog.Allow, Sent: "server"}
			// Copilot says nothing of the card: the answer's source is not a human response.
			ans1 := permlog.Event{Ev: "answer", At: at("11"), ID: "req-1", Answer: permlog.Allow, By: permlog.Unknown}
			ans2 := permlog.Event{Ev: "answer", At: at("12"), ID: "req-2", Answer: permlog.Allow, By: permlog.Unknown}
			if order == "card after the answer" {
				evs = append(evs, ans1, ans2, permlog.Event{Ev: "card", At: at("13"), ID: "req-2", Answer: permlog.Allow, Sent: "server"})
			} else {
				evs = append(evs, card, ans1, ans2)
			}
			recs := permlog.Fold("alpha", evs)
			if len(recs) != 2 {
				t.Fatalf("got %d records, want 2: %+v", len(recs), recs)
			}
			if recs[1].Via != permlog.Card || recs[1].Sent != "server" {
				t.Errorf("the prompt the card answered is via %q sent %q, want card and server: %+v", recs[1].Via, recs[1].Sent, recs[1])
			}
			if recs[0].Via == permlog.Card || recs[0].Sent != "" {
				t.Errorf("the other prompt, answered at the same time, took the card: %+v", recs[0])
			}
			if recs[1].Answer != permlog.Allow {
				t.Errorf("the answer is %q, want allow", recs[1].Answer)
			}
		})
	}
}

func TestACardWithoutARequestIdStillMatchesByTimeAndCarriesItsSentField(t *testing.T) {
	evs := append(serverPrompts("req-1"),
		permlog.Event{Ev: "card", At: at("05"), Answer: permlog.Allow, Sent: "keys"},
		permlog.Event{Ev: "answer", At: at("06"), ID: "req-1", Answer: permlog.Allow, By: permlog.Person})
	recs := permlog.Fold("alpha", evs)
	if len(recs) != 1 || recs[0].Via != permlog.Card {
		t.Fatalf("a card with no id between the prompt and its answer is the card's: %+v", recs)
	}
	if recs[0].Sent != "keys" {
		t.Errorf("the record's sent = %q, want keys, the way the card said", recs[0].Sent)
	}
}

func TestACardForAnotherRequestDoesNotTakeAPromptTheTerminalAnswered(t *testing.T) {
	evs := append(serverPrompts("req-1", "req-2"),
		permlog.Event{Ev: "card", At: at("10"), ID: "req-2", Answer: permlog.Allow, Sent: "server"},
		permlog.Event{Ev: "answer", At: at("11"), ID: "req-1", Answer: permlog.Allow, By: permlog.Person},
		permlog.Event{Ev: "answer", At: at("12"), ID: "req-2", Answer: permlog.Allow, By: permlog.Unknown})
	recs := permlog.Fold("alpha", evs)
	if recs[0].Via != permlog.Terminal {
		t.Errorf("the prompt answered in the terminal is via %q, want terminal: %+v", recs[0].Via, recs[0])
	}
	if recs[1].Via != permlog.Card {
		t.Errorf("the prompt the card answered is via %q, want card: %+v", recs[1].Via, recs[1])
	}
}
