package permlog_test

// An allow rule's answer to a running ship's prompt, as the permission log folds it.

import (
	"testing"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/permlog"
)

func ruleCard(id string) permlog.Event {
	return permlog.Event{Ev: "card", At: at("10"), ID: id, Answer: permlog.Allow, Sent: "server", Rule: "shell(ls)"}
}

// ruleAnswered is the log of one prompt a rule answered, in the order named.
func ruleAnswered(order string) []permlog.Event {
	launch := permlog.Event{Ev: "launch", At: at("00"), Harness: "copilot", Fleet: "work", Repo: "acme/widgets"}
	ask := permlog.Event{Ev: "ask", At: at("01"), ID: "req-1", Call: &permlog.Call{Tool: "shell", Kind: "shell", Command: "ls", Identifiers: []string{"ls"}}}
	done := permlog.Event{Ev: "answer", At: at("11"), ID: "req-1", Answer: permlog.Allow, By: permlog.Unknown}
	switch order {
	case "card first":
		return []permlog.Event{launch, ruleCard("req-1"), ask, done}
	case "card between":
		return []permlog.Event{launch, ask, ruleCard("req-1"), done}
	}
	return []permlog.Event{launch, ask, done, ruleCard("req-1")}
}

func TestARuleAnswerIsLoggedAsTheRulesInAnyOrder(t *testing.T) {
	for _, order := range []string{"card first", "card between", "card last"} {
		t.Run(order, func(t *testing.T) {
			recs := permlog.Fold("alpha", ruleAnswered(order))
			if len(recs) != 1 {
				t.Fatalf("got %d records, want 1: %+v", len(recs), recs)
			}
			r := recs[0]
			if r.By != permlog.Rule || r.Rule != "shell(ls)" || r.Answer != permlog.Allow || r.Sent != "server" {
				t.Errorf("by %q rule %q answer %q sent %q, want rule, shell(ls), allow, server", r.By, r.Rule, r.Answer, r.Sent)
			}
			if r.Via == permlog.Card {
				t.Errorf("via = %q, which says a person used the card", r.Via)
			}
		})
	}
}

func TestARuleAnswerProposesNoAllowRule(t *testing.T) {
	recs := permlog.Fold("alpha", ruleAnswered("card last"))
	prompts := []allowrules.Prompt{{Record: recs[0]}}
	got, _ := allowrules.Candidates(prompts, nil, "/Users/me/.admiral")
	if len(got) != 0 {
		t.Errorf("a prompt a rule answered was proposed: %+v", got[0].Rule)
	}
}
