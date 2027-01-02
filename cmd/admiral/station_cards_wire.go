package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/needcard"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

// needCardsCapability says a station posts the item cards of the ships it launched on another.
const needCardsCapability = "crossed-need-cards"

// stationRecords is what the relay holds of each station; *relay.Relay is one.
type stationRecords interface {
	Held(station string) ([]json.RawMessage, bool)
	ListedItems(station string) ([]json.RawMessage, bool)
}

// crossedStations is every paired station's ships and items for the chat's cards.
func crossedStations(paired func() []auth.PairedStation, r stationRecords) func() []chat.CrossedStation {
	return func() []chat.CrossedStation {
		var out []chat.CrossedStation
		for _, st := range paired() { // every paired one: a station left out is taken as removed
			held, whole := r.Held(st.ID)
			items, itemsWhole := r.ListedItems(st.ID)
			out = append(out, chat.CrossedStation{ID: st.ID, Name: st.Name, Whole: whole, Ships: ships.Decode(held), Items: items, ItemsWhole: itemsWhole})
		}
		return out
	}
}

// pushCards names need cards for the push watcher as the chat's own pass posts them; call it after wireStationCards.
func pushCards(configured func(fleet string) bool, c *chat.Service) needcard.Resolver {
	return needcard.Resolver{Configured: configured, StandsBack: c.StandsBack}
}

// wireStationCards joins the chat's cards for ships other stations run to the relay that reaches them.
func wireStationCards(r *relay.Relay, c *chat.Service, listWhole, shipsWhole func() bool, changed ...func()) {
	c.AnswerCrossedStop = func(ctx context.Context, station, session string, a ships.StopAnswer) error {
		err := r.AnswerStop(ctx, station, session, relay.StopAnswer{StopID: a.StopID, Reason: a.Reason, Choice: a.Choice, Text: a.Text})
		// The chat settles a passed stop's card only for the ships package's own error.
		if errors.Is(err, relay.ErrStopMoved) {
			return ships.ErrStopMoved
		}
		return err
	}
	c.AnswerCrossedItem = func(ctx context.Context, station, session, item, action string, body []byte) ([]byte, error) {
		reply, err := r.AnswerItem(ctx, station, session, item, action, body)
		if errors.Is(err, relay.ErrItemAnswered) {
			return nil, fmt.Errorf("%w: %w", chat.ErrItemAnswered, err)
		}
		return reply, err
	}
	// Unsure leaves the card to this one: a second card is harmless, none is not. The launching station posts none from
	// a list it was not sent whole.
	c.StandsBack = func(session string) bool {
		whole := shipsWhole() // before the list, which is then at least as whole
		return whole && slices.ContainsFunc(c.Ships(), func(sh ships.Ship) bool {
			return sh.Session == session && sh.LaunchingStation != "" && r.HasCapability(sh.LaunchingStation, needCardsCapability)
		}) && listWhole()
	}
	itemsChanged := r.ItemsChanged
	r.ItemsChanged = func() {
		if itemsChanged != nil {
			itemsChanged()
		}
		c.InboxChanged()
	}
	r.Changed = func() {
		for _, f := range changed {
			f()
		}
		c.ShipsChanged()
	}
}
