package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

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
	wireStationCards(r, c, wholeList, wholeList)
	err := c.AnswerCrossedStop(context.Background(), "far", "saltpaw", ships.StopAnswer{StopID: "one", Reason: "permission:Bash", Choice: "allow"})
	if !errors.Is(err, ships.ErrStopMoved) {
		t.Errorf("answering a passed stop = %v, want ships.ErrStopMoved", err)
	}
}

func TestAnAnswerToAnotherStationsItemReachesItAndItsAlreadyAnsweredIsTheChats(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"answered":         {http.StatusOK, `{"answered":"q-1"}`, nil},
		"already answered": {http.StatusConflict, `{"error":"item q-1 is already answered"}`, chat.ErrItemAnswered},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			t.Cleanup(there.Close)
			r := &relay.Relay{Stations: onePaired{ID: "far", Name: "Far Otter", URL: there.URL, Token: "fake-token-far"}}
			svc := &chat.Service{Home: t.TempDir()}
			wireStationCards(r, svc, wholeList, wholeList)
			if svc.AnswerCrossedItem == nil {
				t.Fatal("the chat has no way to answer another station's item")
			}
			got, err := svc.AnswerCrossedItem(context.Background(), "far", "saltpaw", "q-1", "answer", []byte(`{}`))
			if !errors.Is(err, c.want) {
				t.Fatalf("AnswerCrossedItem = %v, want %v", err, c.want)
			}
			if c.want == nil && string(got) != c.body {
				t.Errorf("AnswerCrossedItem returned %s, want the station's answer %s", got, c.body)
			}
		})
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
	wireStationCards(r, c, wholeList, wholeList, func() { others++ })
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

func TestAChangeInAnotherStationsItemsRunsTheNeedCardPass(t *testing.T) {
	t.Parallel()
	passes, others := make(chan struct{}), 0
	r := &relay.Relay{ItemsChanged: func() { others++ }}
	ctx, cancel := context.WithCancel(context.Background())
	c := &chat.Service{Home: t.TempDir(), Inbox: &inbox.Service{}, Config: func() *config.Config { return &config.Config{} }, Ships: func() []ships.Ship { return nil },
		CrossedStations: func() []chat.CrossedStation {
			select {
			case passes <- struct{}{}:
			case <-ctx.Done():
			}
			return nil
		}}
	wireStationCards(r, c, wholeList, wholeList)
	done := make(chan struct{})
	go func() { defer close(done); c.RunNeedCards(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	<-passes
	r.ItemsChanged()
	select {
	case <-passes:
	case <-time.After(10 * time.Second):
		t.Fatal("a change in another station\x27s items ran no need card pass")
	}
	if others != 1 {
		t.Errorf("the listener set before was told %d times, want once", others)
	}
}

func wholeList() bool { return true }

func TestThisStationStandsBackOnlyForAShipAPairedStationLaunchedAndSaysItPostsCardsFor(t *testing.T) {
	t.Parallel()
	const posts = `["crossed-need-cards"]`
	for name, c := range map[string]struct {
		caps  string
		whole bool
		ships bool
		want  bool
	}{
		"it says it posts them":                   {posts, true, true, true},
		"an older station":                        {`["ships"]`, true, true, false},
		"this Inbox's list does not go out whole": {posts, false, true, false},
		"this station's ship list is not whole":   {posts, true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			probed := make(chan struct{})
			var once sync.Once
			there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/api/version" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"api_versions":[1],"capabilities":`+c.caps+`}`)
					return
				}
				// The relay subscribes only once it has read the version answer.
				once.Do(func() { close(probed) })
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(there.Close)
			r := &relay.Relay{Self: "here", Stations: onePaired{ID: "far", Name: "Far Otter", URL: there.URL, Token: "fake-token-far"}}
			svc := &chat.Service{Home: t.TempDir(), StationID: "here", Ships: func() []ships.Ship {
				return []ships.Ship{{Session: "from-far", LaunchingStation: "far"}, {Session: "from-gone", LaunchingStation: "gone"}, {Session: "own"}}
			}}
			wireStationCards(r, svc, func() bool { return c.whole }, func() bool { return c.ships })
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); r.Run(ctx) }()
			t.Cleanup(func() { cancel(); <-done })
			<-probed
			if svc.StandsBack == nil {
				t.Fatal("the chat is not told when to stand back")
			}

			for session, want := range map[string]bool{"from-far": c.want, "from-gone": false, "own": false, "no-such": false} {
				if got := svc.StandsBack(session); got != want {
					t.Errorf("StandsBack(%s) = %t, want %t", session, got, want)
				}
			}
		})
	}
}

type heldRecords struct{}

func (heldRecords) Held(string) ([]json.RawMessage, bool) {
	return []json.RawMessage{json.RawMessage(`{"session":"saltpaw"}`)}, true
}

func (heldRecords) ListedItems(string) ([]json.RawMessage, bool) {
	return []json.RawMessage{json.RawMessage(`{"id":"q-1"}`)}, true
}

func TestTheChatIsGivenEachPairedStationsShipsAndItems(t *testing.T) {
	t.Parallel()
	got := crossedStations(onePaired{ID: "far", Name: "Far Otter"}.PairedStations, heldRecords{})()
	if len(got) != 1 || len(got[0].Ships) != 1 || !got[0].Whole || len(got[0].Items) != 1 || !got[0].ItemsWhole {
		t.Errorf("stations = %+v, want far with its ship and item, both lists whole", got)
	}
}

func TestThePushWatcherStandsBackAsTheChatDoes(t *testing.T) {
	t.Parallel()
	c := &chat.Service{StandsBack: func(session string) bool { return session == "from-far" }}
	res := pushCards(func(string) bool { return true }, c)
	if res.StandsBack == nil || !res.StandsBack("from-far") || res.StandsBack("own") {
		t.Error("the push watcher would name a card the chat does not post")
	}
}
