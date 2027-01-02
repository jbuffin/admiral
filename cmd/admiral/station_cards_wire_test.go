package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/chat"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/relay"
	"github.com/jbuffin/admiral/internal/ships"
)

type onePaired auth.PairedStation

func (p onePaired) PairedStations() []auth.PairedStation {
	return []auth.PairedStation{auth.PairedStation(p)}
}
func (onePaired) OnStationsChanged(func()) {}

func TestAPassedStopOnAnotherStationIsThisStationsPassedStop(t *testing.T) {
	t.Parallel()
	there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": inbox.StopAnsweredSays("ship saltpaw")})
	}))
	t.Cleanup(there.Close)
	r := &relay.Relay{Stations: onePaired{ID: "far", Name: "Far Otter", URL: there.URL, Token: "fake-token-far"}}
	c := &chat.Service{Home: t.TempDir()}
	wireStationCards(r, c)
	err := c.AnswerCrossedStop(context.Background(), "far", "saltpaw", ships.StopAnswer{StopID: "one", Reason: "permission:Bash", Choice: "allow"})
	if !errors.Is(err, ships.ErrStopMoved) {
		t.Errorf("answering a passed stop = %v, want ships.ErrStopMoved", err)
	}
}

func TestAChangeInAnotherStationsShipsRunsTheNeedCardPass(t *testing.T) {
	t.Parallel()
	passes, others := make(chan struct{}), 0
	r := &relay.Relay{}
	ctx, cancel := context.WithCancel(context.Background())
	c := &chat.Service{Home: t.TempDir(), Inbox: &inbox.Service{}, Config: func() *config.Config { return &config.Config{} }, Ships: func() []ships.Ship { return nil },
		CrossedStations: func() []chat.CrossedStation {
			select {
			case passes <- struct{}{}:
			case <-ctx.Done():
			}
			return nil
		}}
	wireStationCards(r, c, func() { others++ })
	done := make(chan struct{})
	go func() { defer close(done); c.RunNeedCards(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	<-passes
	r.Changed()
	<-passes
	if others != 1 {
		t.Errorf("the other listeners were told %d times, want once", others)
	}
}
