// Package relay carries other stations' ships to this Admiral, and this Admiral's calls on them to theirs.
package relay

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/server"
)

// Stations is the paired stations and when they change; *auth.Auth is one.
type Stations interface {
	PairedStations() []auth.PairedStation
	OnStationsChanged(changed func())
}

var _ Stations = (*auth.Auth)(nil)

type Relay struct {
	// Self is this Admiral's station ID.
	Self     string
	Stations Stations
	// StationOf is the station making the request, empty for any other caller.
	StationOf func(*http.Request) string
	// Local serves this Admiral's own routes, for a call addressed to its own station ID.
	Local http.Handler
	// After is the reconnect delay; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Changed is called, with no lock held, when any station's ships change.
	Changed func()
	// MaxMessage and MaxShips cap what one station can make this Admiral hold; zero means the default.
	MaxMessage int64
	MaxShips   int
	// PingEvery is how often a quiet station is asked whether it is still there, and how long it has to answer; zero means the default.
	PingEvery time.Duration
	// Timeout bounds a forwarded call; zero means the default.
	Timeout time.Duration
	// AnswerTimeout bounds a forwarded answer, which takes longer; zero means the default.
	AnswerTimeout time.Duration
	// DialDeadline bounds a relayed bridge's handshake with its station; nil means context.WithTimeout.
	DialDeadline func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	mu      sync.Mutex
	feeds   map[string]*stationFeed
	bridges map[*relayedBridge]struct{}
}

// A redirect is never followed, so a station's token reaches only that station.
var stationClient = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Run keeps a subscription to every paired station until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	changed := make(chan struct{}, 1)
	r.Stations.OnStationsChanged(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	var running sync.WaitGroup
	defer running.Wait()
	for {
		r.reconcile(ctx, &running)
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

func (r *Relay) Connected(*server.Client) {}

func (r *Relay) changed() {
	if r.Changed != nil {
		r.Changed()
	}
}
