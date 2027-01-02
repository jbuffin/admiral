package main

import (
	"context"
	"errors"

	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

// wireStationCards joins the chat's cards for ships other stations run to the relay that reaches them.
func wireStationCards(r *relay.Relay, c *chat.Service, changed ...func()) {
	c.AnswerCrossedStop = func(ctx context.Context, station, session string, a ships.StopAnswer) error {
		err := r.AnswerStop(ctx, station, session, relay.StopAnswer{StopID: a.StopID, Reason: a.Reason, Choice: a.Choice, Text: a.Text})
		// The chat settles a passed stop's card only for the ships package's own error.
		if errors.Is(err, relay.ErrStopMoved) {
			return ships.ErrStopMoved
		}
		return err
	}
	r.Changed = func() {
		for _, f := range changed {
			f()
		}
		c.ShipsChanged()
	}
}
