package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// copilotPane is a Copilot boat's pane showing one captured screen.
type copilotPane struct {
	sessionhost.Ops
	screen string
	sent   []string
}

func (p *copilotPane) Capture(context.Context, sessionhost.PaneID) (string, error) {
	return p.screen, nil
}

func (p *copilotPane) Paste(context.Context, sessionhost.PaneID, string, bool) error {
	p.sent = append(p.sent, "paste")
	return nil
}

func (p *copilotPane) SendKey(context.Context, sessionhost.PaneID, sessionhost.Key) error {
	p.sent = append(p.sent, "enter")
	return nil
}

func TestSubmitHoldsTextForACopilotBoatShowingADialog(t *testing.T) {
	screen, err := os.ReadFile(filepath.Join("..", "keymap", "testdata", "copilot", "nobox-permission.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pane := &copilotPane{screen: string(screen)}

	err = (&crewShip{ops: pane}).submit(sessionhost.Crew{Name: "scout", PaneID: "%1", Harness: "copilot"}, "run the tests")

	if err == nil || err.Error() != "Message held. Check the Terminal tab." {
		t.Errorf("submit: %v, want the message held", err)
	}
	if !slices.Equal(pane.sent, nil) {
		t.Errorf("the boat was sent %v, want nothing", pane.sent)
	}
}
