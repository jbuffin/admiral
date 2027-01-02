package needcard_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestAPromptOnlyTheTerminalAnswersOffersNoChoice(t *testing.T) {
	r := needcard.Resolver{Configured: func(string) bool { return true }}
	sh := ships.Ship{Session: "s", Fleet: "work", Harness: "copilot", Status: ships.StatusNeedsYou,
		Reason: "notification:permission_prompt", StopID: "0123456789abcdef"}
	if _, choices := r.ForShip(sh); len(choices) == 0 {
		t.Fatal("a ship a card can answer offers no choice")
	}
	sh.Terminal = &ships.TerminalWait{Permission: true}
	if id, choices := r.ForShip(sh); id == "" || len(choices) != 0 {
		t.Errorf("card %q with choices %v, want a card with none", id, choices)
	}
}

func TestAnItemOfAShipAnotherStationPostsForHasNoCardHere(t *testing.T) {
	r := needcard.Resolver{Configured: func(string) bool { return true }, StandsBack: func(session string) bool { return session == "s-crossed" }}
	item := func(session string) inbox.Item {
		it, err := inbox.ParseItem([]byte(`{"version":1,"id":"q-1","kind":"question","created":"2026-10-22T10:00:00Z","title":"Which way?","question":{"questions":[{"id":"1","text":"Pick","options":[{"label":"A"}]}]}}`), session, "q-1")
		if err != nil {
			t.Fatal(err)
		}
		it.Fleet = "work"
		return it
	}
	if id, choices := r.ForItem(item("s-crossed")); id != "" || len(choices) != 0 {
		t.Errorf("crossed ship's item: card %q with choices %v, want none", id, choices)
	}
	if id, _ := r.ForItem(item("s-here")); id == "" {
		t.Error("another ship's item has no card")
	}
	r.StandsBack = func(string) bool { return true }
	rules, err := inbox.ParseItem([]byte(`{"version":1,"id":"ar-1","kind":"allow_rules","created":"2026-10-22T10:00:00Z","title":"Allow these","allow_rules":{"fleet":"work","cards":[{"id":"1","harness":"claude","repo":"acme/app","rule":"Bash(gh pr view:*)","count":1,"prompts":[]}]}}`), "_admiral", "ar-1")
	if err != nil {
		t.Fatal(err)
	}
	rules.Fleet = "work"
	if id, _ := r.ForItem(rules); id == "" {
		t.Error("a fleet's allow rules have no card when this station stands back")
	}
}
