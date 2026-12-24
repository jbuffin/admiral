package ships

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/standing"
)

// retriesItself says the request is a feedback or return wake, which the poll sends again on its own.
func retriesItself(req launcher.Request) bool {
	return !req.Relaunch() && (req.By == "feedback" || req.By == "return")
}

// isWake says the request is a round of a moored ship, not a launch.
func isWake(req launcher.Request) bool {
	return retriesItself(req) || req.Round > 0 || req.Resume() || req.Relaunch()
}

// heldKey is the same for the same work held again, so a retry replaces its entry: a commitment or its child under the commitment key,
// a routine run under its trigger, a chat launch under its chat key, an order under its id, and anything else under a hash of what makes it that launch.
func heldKey(req launcher.Request) string {
	switch {
	case isWake(req):
		return "wake:" + cmpFirst(req.Session, req.Name)
	case req.CommitmentKey != "":
		return req.CommitmentKey
	case req.TriggerID != "":
		return req.TriggerID
	case req.ChatOption() != "":
		return req.ChatOption()
	case req.Source != "" && req.OrderID != "":
		return "order:" + req.Source + ":" + req.OrderID
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{req.Fleet, req.Harness, req.Via, req.Dir, req.Skill.Kind, req.Skill.Name, req.Title, req.Text, req.EventURL}, "\x00")))
	return "launch:" + hex.EncodeToString(sum[:8])
}

func (s *Service) heldNow() time.Time {
	if s.riskNow != nil {
		return s.riskNow().UTC()
	}
	return time.Now().UTC()
}

// holdLaunch keeps what the gate refused so the Accept that follows can run it; a wake is only named, as one the poll retries or one nothing does.
func (s *Service) holdLaunch(req launcher.Request, platform, message string) error {
	r := inbox.RiskUnaccepted{Fleet: req.Fleet, Harness: req.Harness, Platform: platform, What: heldWhat(req), At: s.heldNow()}
	h := inbox.HeldLaunch{Key: heldKey(req), What: r.What, At: r.At, Wake: retriesItself(req), NoRetry: isWake(req) && !retriesItself(req)}
	if h.Replayable() {
		raw, err := marshalHeld(req)
		if err != nil {
			return err
		}
		h.Request = raw
	}
	return inbox.HoldLaunch(s.Launcher.Home, r, h, message)
}

// ReplayHeld launches each launch held for the key through Launch, as the unattended launch it was, and closes the item once nothing replayable is held.
// A started, already started or dropped launch is forgotten; a refused one stays held with its reason.
func (s *Service) ReplayHeld(ctx context.Context, fleet, harness, platform string) []riskaccept.HeldResult {
	s.replayMu.Lock()
	defer s.replayMu.Unlock()
	home := s.Launcher.Home
	held, err := inbox.HeldLaunches(home, fleet, harness, platform)
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: reading the launches held for %s on %s: %v\n", harness, fleet, err)
		return nil
	}
	results := []riskaccept.HeldResult{}
	var done []string
	for _, h := range held {
		if !h.Replayable() {
			continue
		}
		res := s.replayOne(ctx, h, fleet, harness)
		results = append(results, res)
		if res.Outcome != riskaccept.OutcomeRefused {
			done = append(done, h.Key)
		}
	}
	if err := inbox.ReleaseHeld(home, fleet, harness, platform, done...); err != nil {
		fmt.Fprintf(s.log(), "admiral: forgetting the launches held for %s on %s: %v\n", harness, fleet, err)
	}
	if err := inbox.SettleRiskUnaccepted(home, fleet, harness, platform); err != nil {
		fmt.Fprintf(s.log(), "admiral: closing the risk acceptance item of %s on %s: %v\n", harness, fleet, err)
	}
	return results
}

func (s *Service) replayOne(ctx context.Context, h inbox.HeldLaunch, fleet, harness string) riskaccept.HeldResult {
	res := riskaccept.HeldResult{Key: h.Key, What: h.What}
	req, err := unmarshalHeld(h.Request)
	if err != nil {
		res.Outcome, res.Message = riskaccept.OutcomeDropped, "its stored launch could not be read: "+err.Error()
		return res
	}
	if req.Fleet != fleet || req.Harness != harness {
		res.Outcome, res.Message = riskaccept.OutcomeDropped, "it was stored for another fleet or harness"
		return res
	}
	if s.HeldWanted != nil && !s.HeldWanted(req) {
		res.Outcome, res.Message = riskaccept.OutcomeDropped, "its campaign or commitment was canceled"
		return res
	}
	if holder, ok := s.heldHolder(req); ok {
		res.Outcome, res.Ship, res.Message = riskaccept.OutcomeAlreadyStarted, holder.Session, "a ship already holds it"
		return res
	}
	// The launcher runs this under its lock, so a cancel that lands during the clone launches nothing.
	canceled := false
	if s.HeldWanted != nil {
		req.Before = func(string) error {
			if s.HeldWanted(req) {
				return nil
			}
			canceled = true
			return errors.New("canceled")
		}
	}
	ship, lerr := s.Launch(ctx, req)
	switch {
	case lerr != nil && canceled:
		res.Outcome, res.Message = riskaccept.OutcomeDropped, "its campaign or commitment was canceled"
	case lerr == nil:
		res.Outcome, res.Ship = riskaccept.OutcomeStarted, ship.Session
	case lerr.Cause == launcher.CauseRoutineHeld, lerr.Cause == launcher.CauseAlreadyLaunched:
		res.Outcome, res.Message = riskaccept.OutcomeAlreadyStarted, lerr.Msg
	default:
		res.Outcome, res.Message = riskaccept.OutcomeRefused, lerr.Msg
	}
	return res
}

// heldHolder is the listed ship that already holds the launch's routine, commitment, chat or order key.
func (s *Service) heldHolder(req launcher.Request) (Ship, bool) {
	chat := req.ChatOption()
	for _, sh := range append(s.List(), s.Pending()...) {
		switch {
		case req.RoutineKey != "" && sh.Routine == req.RoutineKey,
			req.CommitmentKey != "" && sh.Commitment == req.CommitmentKey,
			chat != "" && sh.Chat == chat,
			req.OrderID != "" && sh.OrderID == req.OrderID && sh.Source == req.Source:
			return sh, true
		}
	}
	return Ship{}, false
}

// heldWire is a launch as the held store keeps it: the request's JSON, and the fields it keeps out of JSON that a replay needs.
type heldWire struct {
	Request launcher.Request `json:"request"`
	Hidden  struct {
		Title, URL, Link, PromptKey, ChatKey, ByFleet, Via, RoutineKey, CommitmentKey, TriggerID, EventText, Template, EventURL string
		QuietGate, Unattended, WorkerLaunched, FromEvent, OnInstruction                                                         bool
		Restricted                                                                                                              standing.Restricted
	} `json:"hidden"`
}

func marshalHeld(req launcher.Request) ([]byte, error) {
	w := heldWire{Request: req}
	h := &w.Hidden
	h.Title, h.URL, h.Link, h.PromptKey, h.ChatKey, h.ByFleet, h.Via = req.Title, req.URL, req.Link, req.PromptKey, req.ChatKey, req.ByFleet, req.Via
	h.RoutineKey, h.CommitmentKey, h.TriggerID = req.RoutineKey, req.CommitmentKey, req.TriggerID
	h.EventText, h.Template, h.EventURL = req.EventText, req.Template, req.EventURL
	h.QuietGate, h.Unattended, h.WorkerLaunched, h.FromEvent, h.OnInstruction = req.QuietGate, req.Unattended, req.WorkerLaunched, req.FromEvent, req.OnInstruction
	h.Restricted = req.Restricted
	return json.Marshal(w)
}

func unmarshalHeld(raw []byte) (launcher.Request, error) {
	var w heldWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return launcher.Request{}, err
	}
	req, h := w.Request, w.Hidden
	req.Title, req.URL, req.Link, req.PromptKey, req.ChatKey, req.ByFleet, req.Via = h.Title, h.URL, h.Link, h.PromptKey, h.ChatKey, h.ByFleet, h.Via
	req.RoutineKey, req.CommitmentKey, req.TriggerID = h.RoutineKey, h.CommitmentKey, h.TriggerID
	req.EventText, req.Template, req.EventURL = h.EventText, h.Template, h.EventURL
	req.QuietGate, req.Unattended, req.WorkerLaunched, req.FromEvent, req.OnInstruction = h.QuietGate, h.Unattended, h.WorkerLaunched, h.FromEvent, h.OnInstruction
	req.Restricted = h.Restricted
	return req, nil
}

// settleHeld forgets the entry a launch that just started was held under, whatever its key, and closes the item once nothing replayable is left.
func (s *Service) settleHeld(req launcher.Request) {
	home := s.Launcher.Home
	if home == "" {
		return
	}
	platform := runtime.GOOS
	if s.RiskAccepted != nil {
		if p, _, _ := s.RiskAccepted(req.Fleet, req.Harness); p != "" {
			platform = p
		}
	}
	if err := inbox.ReleaseHeld(home, req.Fleet, req.Harness, platform, heldKey(req)); err != nil {
		fmt.Fprintf(s.log(), "admiral: releasing a held launch of %s on %s: %v\n", req.Harness, req.Fleet, err)
	}
	if err := inbox.SettleRiskUnaccepted(home, req.Fleet, req.Harness, platform); err != nil {
		fmt.Fprintf(s.log(), "admiral: closing the risk acceptance item of %s on %s: %v\n", req.Harness, req.Fleet, err)
	}
}
