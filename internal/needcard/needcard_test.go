package needcard_test

import (
	"testing"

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
