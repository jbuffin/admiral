// Package relay carries other stations' ships, inbox items and attention entries to this Admiral, and this Admiral's calls on them to theirs.
package relay

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/server"
)

// Stations is the paired stations and when they change; *auth.Auth is one.
type Stations interface {
	PairedStations() []auth.PairedStation
	OnStationsChanged(changed func())
}

var _ Stations = (*auth.Auth)(nil)

// Links is the group's fleet links; *auth.Auth is one.
type Links interface {
	// LinkedFleet is the link holding fleet on station, and its fleet on other, empty when it has none there.
	LinkedFleet(station, fleet, other string) (member string, link []auth.FleetRef, linked bool)
	// CheckLink is why a launch can't make or join a link of these fleets, its own first, with the status; why is empty when it can.
	CheckLink(fleets []auth.FleetRef) (status int, why string)
	// MakeLink links a launch's fleets, its own first, by a new link or by joining that one's; why is empty when it did.
	MakeLink(fleets []auth.FleetRef) (id string, status int, why string)
}

var _ Links = (*auth.Auth)(nil)

// Recents keeps where the group last launched; *auth.Auth is one.
type Recents interface {
	// RecordLaunch notes that a launch on station just started.
	RecordLaunch(station string) error
}

var _ Recents = (*auth.Auth)(nil)

// Orders reads this station's own sources for a launch on another station; *ships.Service is one.
type Orders interface {
	// ResolveOrder reads an order without holding it.
	ResolveOrder(source, id string) (launcher.SentOrder, *launcher.Error)
	// ClaimOrder reads an order and holds it until the claim's outcome.
	ClaimOrder(launcher.OrderAsk) (launcher.OrderClaim, *launcher.Error)
	// ClaimIssues holds this station's claim on issues until release; byFleet is set for AdmiralBot's launch.
	ClaimIssues(issues []string, anyway bool, byFleet string) (release func(), lerr *launcher.Error)
}

type Relay struct {
	// Refused is told of a station that answers 410 to the token held for it, with what it said.
	Refused func(stationID, token string, body []byte)
	// Self is this Admiral's station ID.
	Self     string
	Stations Stations
	// Links decides the fleet a launch on another station uses.
	Links Links
	// Store keeps the stations' ships across a restart; nil means they are held in memory only.
	Store *FileStore
	// Recents is told of each launch that started.
	Recents Recents
	// Orders resolves and claims the orders a launch on another station names.
	Orders Orders
	// Chat does this station's part of AdmiralBot's launch on another station; nil refuses such a launch.
	Chat Chat
	// HasFleet reports whether this Admiral has the fleet with that key.
	HasFleet func(key string) bool
	// StationOf is the station making the request, empty for any other caller.
	StationOf func(*http.Request) string
	// Local serves this Admiral's own routes, for a call addressed to its own station ID.
	Local http.Handler
	// MergeGuard wraps a relayed route that can merge, before it is forwarded.
	MergeGuard func(http.Handler) http.Handler
	// After is the reconnect delay; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Now is the clock a station's offline state is timed by; nil means time.Now.
	Now func() time.Time
	// AfterFunc times how long a station is unreachable; nil means time.AfterFunc.
	AfterFunc func(time.Duration, func()) (stop func())
	// SelfName is this station's name.
	SelfName func() string
	// OwnFleet is the fleet name of a ship of this station, which no station feed lists, else "".
	OwnFleet func(session string) string
	// Dial makes each connection to a station; nil means the system's own.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// OfflineAfter is how long a station is unreachable before it counts as offline; zero means the default.
	OfflineAfter time.Duration
	// Changed is called, with no lock held, when any station's ships change.
	Changed func()
	// Listed is called, with no lock held, before Changed when a new connection gives its first list.
	Listed func()
	// ItemsChanged and AttentionChanged are Changed for the items and the attention entries.
	ItemsChanged     func()
	AttentionChanged func()
	// WentOffline and CameBack are told, with no lock held, once per outage: the station turned offline at that time, or returned.
	WentOffline func(id, name string, at time.Time)
	CameBack    func(id string, at time.Time)
	// Pushed is handed, with no lock held, each event a station decided, as it sent it. It must not block.
	Pushed func(stationID string, msg []byte)
	// MaxItems caps the items one station can list; zero means the default.
	MaxItems int
	// MaxMessage and MaxShips cap what one station can make this Admiral hold; zero means the default.
	MaxMessage int64
	MaxShips   int
	// PingEvery is how often a quiet station is asked whether it is still there, and how long it has to answer; zero means the default.
	PingEvery time.Duration
	// Timeout bounds a forwarded call; zero means the default.
	Timeout time.Duration
	// AnswerTimeout bounds a forwarded call on a slow route; zero means the default.
	AnswerTimeout time.Duration
	// Deadline applies those two to a forwarded call or a bridge or conversation dial; nil means context.WithTimeout, and a test can expire it without a clock.
	Deadline func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	dialing sync.Once
	loading sync.Once
	dialed  *http.Client

	mu      sync.Mutex
	feeds   map[string]*stationFeed
	bridges map[*relayedBridge]struct{}
	links   map[linkID]*conversationLink
	// stored is what Store should hold, by station ID.
	stored    map[string]storedStation
	unwritten chan struct{}
}

// A redirect is never followed, so a station's token reaches only that station.
var stationClient = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// client is the one every call to a station goes through, so their connections are pooled together.
func (r *Relay) client() *http.Client {
	r.dialing.Do(func() {
		r.dialed = stationClient
		if r.Dial != nil {
			c := *stationClient
			// A custom dial would otherwise turn HTTP/2 off.
			c.Transport = &http.Transport{DialContext: r.Dial, ForceAttemptHTTP2: true}
			r.dialed = &c
		}
	})
	return r.dialed
}

// Load reads the stored ships, so Ships lists them before Run. Run calls it if nothing has.
func (r *Relay) Load() {
	r.loading.Do(func() {
		if r.Store == nil {
			return
		}
		r.unwritten = make(chan struct{}, 1)
		r.loadStore()
	})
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
	if r.Store != nil {
		r.Load()
		quit, written := make(chan struct{}), make(chan struct{})
		go func() { defer close(written); r.writeStore(quit) }()
		// Deferred before running.Wait, so it runs once no feed can change the store or see another message.
		defer func() {
			r.mu.Lock()
			for _, f := range r.feeds {
				r.keep(f, true)
			}
			r.mu.Unlock()
			close(quit)
			<-written
		}()
	}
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

func (r *Relay) deadline(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if r.Deadline != nil {
		return r.Deadline(ctx, d)
	}
	return context.WithTimeout(ctx, d)
}

func (r *Relay) changed() { call(r.Changed) }

func call(f func()) {
	if f != nil {
		f()
	}
}
