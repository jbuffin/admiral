package ships

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/state"
)

// ResolveOrder reads an order of this station's own sources without holding it.
func (s *Service) ResolveOrder(source, id string) (launcher.SentOrder, *launcher.Error) {
	text, title, repo, url, panel, lerr := s.Orders.Order(source, id)
	if lerr != nil {
		return launcher.SentOrder{}, lerr
	}
	return launcher.SentOrder{Text: text, Title: title, Repo: repo, URL: url, View: panel}, nil
}

// stackOf is the GitHub stack the order sits in: its URL is the order a stack launch holds, and its title the ship's.
func (s *Service) stackOf(source, layer string) (url, title string, lerr *launcher.Error) {
	number, url, ok := s.Orders.Stack(source, layer)
	if !ok {
		return "", "", &launcher.Error{Status: http.StatusBadRequest, Msg: "that order is in no GitHub stack"}
	}
	return url, "Stack #" + strconv.Itoa(number), nil
}

// ClaimOrder resolves an order and holds it for a launch on another station.
func (s *Service) ClaimOrder(ask launcher.OrderAsk) (claim launcher.OrderClaim, lerr *launcher.Error) {
	if !s.Host.ReadFor("") {
		return claim, &launcher.Error{Status: http.StatusServiceUnavailable, Msg: NotKnownMsg, Wait: WaitHost, Cause: launcher.CauseHost}
	}
	id, stackTitle := ask.OrderID, ""
	if ask.Stack {
		if id, stackTitle, lerr = s.stackOf(ask.Source, ask.OrderID); lerr != nil {
			return claim, lerr
		}
	}
	key := OrderKey{ask.Source, id}
	by := launcher.Request{ByFleet: ask.ByFleet}
	if !s.lockOrder(key) {
		return claim, s.orderRefused(by, key)
	}
	held := false
	defer func() {
		if !held {
			s.unlockOrder(key)
		}
	}()
	if _, elsewhere := s.orderElsewhere(key); !ask.Anyway && (elsewhere || HiddenOrders(s.List())[key]) {
		return claim, s.orderRefused(by, key)
	}
	order, lerr := s.ResolveOrder(ask.Source, ask.OrderID)
	if lerr != nil {
		return claim, lerr
	}
	if ask.Stack {
		order.Text, order.Title, order.URL = id, stackTitle, id
		order.Layers = s.Orders.StackPRs(ask.Source, ask.OrderID)
	}
	if lerr := s.ownIssueClaim(by, order.URL, ask.Anyway); lerr != nil {
		return claim, lerr
	}
	record := rand.Text()
	sent := state.SentOrder{Source: ask.Source, OrderID: id, Station: ask.Station, StationName: ask.StationName, At: s.now(), Stack: ask.Stack}
	s.setSending(record, true)
	if err := s.State.SetSentOrder(record, sent); err != nil {
		s.dropSentOrder(record)
		s.setSending(record, false)
		return claim, &launcher.Error{Status: http.StatusInternalServerError, Msg: "the launch cannot be recorded: " + err.Error()}
	}
	held = true
	var once sync.Once
	end := func(outcome func()) {
		once.Do(func() {
			outcome()
			s.setSending(record, false)
			s.unlockOrder(key)
		})
	}
	keep := func(session string) {
		sent.Session, sent.At = session, s.now()
		s.sentMu.Lock()
		defer s.sentMu.Unlock()
		s.setSentOrder(record, sent)
	}
	return launcher.OrderClaim{
		OrderID: id,
		Order:   order,
		Sent: func(session string) {
			end(func() {
				// Persisted before the call, so a restart can miss telling the source but never tells it twice.
				sent.Told = !ask.Stack
				keep(session)
				if !ask.Stack {
					s.Orders.Launched(ask.Source, id)
				}
			})
			s.sweepSentOrders()
		},
		Refused: func() { end(func() { s.dropSentOrder(record) }) },
		Unanswered: func() {
			end(func() { keep("") })
			// A listing that arrived during the call was skipped.
			s.sweepSentOrders()
		},
	}, nil
}

// ClaimIssues holds this station's claim on the issues of a launch with no source sent to another station, until release.
func (s *Service) ClaimIssues(issues []string, anyway bool, byFleet string) (release func(), lerr *launcher.Error) {
	if !s.Host.ReadFor("") {
		return nil, &launcher.Error{Status: http.StatusServiceUnavailable, Msg: NotKnownMsg, Wait: WaitHost, Cause: launcher.CauseHost}
	}
	issues = distinctIssues(issues)
	if holder, ok := s.lockIssues(issues, "a launch in flight"); !ok {
		return nil, issueHeld(holder, "")
	}
	release = func() { s.unlockIssues(issues) }
	// AdmiralBot's never opens a second ship, and it is told only the holder's fleet, even its own.
	if sh, held := s.ownHolder(issues, ""); held && (!anyway || byFleet != "") {
		release()
		if byFleet != "" {
			return nil, issueHeld("a ship in fleet "+cmpName(sh.FleetName, sh.Fleet), "")
		}
		return nil, issueHeld(cmpName(sh.Name, sh.Session), sh.Session)
	}
	return release, nil
}

// ownIssueClaim keeps this station's claim hard for an order sent to another station, which would see it as soft.
func (s *Service) ownIssueClaim(by launcher.Request, url string, anyway bool) *launcher.Error {
	k, ok := ClaimKey(url)
	if !ok {
		return nil
	}
	s.mu.Lock()
	holder, inFlight := s.issueLocks[k]
	s.mu.Unlock()
	if inFlight {
		return issueHeld(holder, "")
	}
	if sh, held := s.ownHolder([]string{url}, ""); held && !anyway {
		return issueHeld(holderOf(by, sh), sh.Session)
	}
	return nil
}

func (s *Service) now() time.Time {
	if s.sentNow != nil {
		return s.sentNow()
	}
	return time.Now()
}

// setSending marks a record whose call is still open, which no listing may free.
func (s *Service) setSending(record string, on bool) {
	s.sentMu.Lock()
	defer s.sentMu.Unlock()
	if s.sending == nil {
		s.sending = map[string]bool{}
	}
	if on {
		s.sending[record] = true
	} else {
		delete(s.sending, record)
	}
}

func (s *Service) setSentOrder(record string, o state.SentOrder) {
	if err := s.State.SetSentOrder(record, o); err != nil {
		fmt.Fprintf(s.log(), "admiral: order %s/%s sent to %s cannot be written, so a restart may lose its hold: %v\n", o.Source, o.OrderID, o.StationName, err)
	}
}

func (s *Service) dropSentOrder(record string) {
	if err := s.State.DropSentOrder(record); err != nil {
		fmt.Fprintf(s.log(), "admiral: a sent order cannot be forgotten, so a restart holds it again: %v\n", err)
	}
}

// groupShip is what a hold reads of another station's ship.
type groupShip struct {
	Session      string `json:"session"`
	Source       string `json:"source"`
	OrderID      string `json:"order_id"`
	OrderStation string `json:"order_station"`
	Station      string `json:"station"`
}

// ofThisStation is the ships among raw that run an order of this station's.
func (s *Service) ofThisStation(raw []json.RawMessage) []groupShip {
	var out []groupShip
	for _, r := range raw {
		var sh groupShip
		if json.Unmarshal(r, &sh) == nil && s.StationID != "" && sh.OrderStation == s.StationID {
			out = append(out, sh)
		}
	}
	return out
}

// sweepSentOrders frees each sent order whose station is unpaired, or whose ship its station listed and now does not,
// or never listed in time. Only a listing from the current connection counts, so a lost feed frees nothing.
func (s *Service) sweepSentOrders() {
	if s.StationListing == nil {
		return
	}
	var paired map[string]string
	if s.PairedStations != nil {
		paired = s.PairedStations()
	}
	// Outside sentMu: the sources are another module's locks.
	for _, o := range s.sweepRecords(paired) {
		s.Orders.Launched(o.Source, o.OrderID)
	}
}

// sweepRecords answers the records whose ship is the first sign their source gets of the launch.
func (s *Service) sweepRecords(paired map[string]string) (untold []state.SentOrder) {
	s.sentMu.Lock()
	defer s.sentMu.Unlock()
	for record, o := range s.State.SentOrders() {
		if s.sending[record] {
			continue
		}
		if _, ok := paired[o.Station]; s.PairedStations != nil && !ok {
			s.dropSentOrder(record)
			continue
		}
		raw, listed := s.StationListing(o.Station)
		if !listed {
			continue
		}
		found := false
		for _, sh := range s.ofThisStation(raw) {
			if sh.Source == o.Source && sh.OrderID == o.OrderID && (o.Session == "" || sh.Session == o.Session) {
				found = true
			}
		}
		switch {
		case found && !o.Seen:
			o.Seen = true
			if !o.Told && !o.Stack {
				o.Told = true
				untold = append(untold, o)
			}
			s.setSentOrder(record, o)
		case !found && (o.Seen || s.now().Sub(o.At) >= listedWithin):
			s.dropSentOrder(record)
		}
	}
	return untold
}

// orderElsewhere is whether another station runs, or was sent, this station's order, and what a refusal calls it.
func (s *Service) orderElsewhere(key OrderKey) (holder string, held bool) {
	s.sweepSentOrders()
	for _, o := range s.State.SentOrders() {
		if o.Source == key.Source && o.OrderID == key.OrderID {
			if o.Session == "" {
				return o.StationName, true
			}
			return o.Session + " on " + o.StationName, true
		}
	}
	if s.StationShips != nil {
		for _, sh := range s.ofThisStation(s.StationShips()) {
			if sh.Source == key.Source && sh.OrderID == key.OrderID {
				name := "another station"
				if s.PairedStations != nil {
					name = cmp.Or(s.PairedStations()[sh.Station], name)
				}
				return sh.Session + " on " + name, true
			}
		}
	}
	return "", false
}
