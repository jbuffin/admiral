package fakehost

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// optionNames copies the host's unexported list, so a row holds the options a tmux row would and no others.
var optionNames = []string{"name", "fleet", "fleet-name", "fleet-color", "harness", "dir",
	"skill", "source", "order", "order_station", "launching-station", "launching-fleet", "launched", "first-launched",
	"title", "url", "link", "titled", "issues", "panel", "resources", "prs", "reviewing", "launch-prs",
	"origin-source", "origin-panel", "model", "skill-kind", "round", "via", "chat", "routine", "commitment", "scout",
	"drafting", "local-only", "branch", "prompt-key", sessionhost.OptEnded, sessionhost.OptNeedsCount,
	sessionhost.OptNeedsSecs, sessionhost.OptStopSince, sessionhost.OptClosedCrew, sessionhost.OptReturning,
	sessionhost.OptStoppedBy, sessionhost.OptHanding, sessionhost.OptHandFailed, sessionhost.OptStopID,
	sessionhost.OptStopAnswered}

// subscriberBuffer is the tmux host's, so a slow reader lags after as many events.
const subscriberBuffer = 256

type subscriber struct{ lagged bool }

// value is the option as the pane sees it: its own, else its window's, else its session's.
func value(s *session, p *pane, name string) string {
	for _, scope := range []map[string]string{p.opts, p.window} {
		if v, set := scope[name]; set {
			return v
		}
	}
	return s.opts[name]
}

// row is false for a session with no pane but crew boats', which the tmux host does not list.
func row(name string, s *session) (sessionhost.Session, bool) {
	out := sessionhost.Session{Name: name, Options: map[string]string{}, Socket: socket}
	found := false
	windows := map[string]int{}
	for _, p := range s.panes {
		out.PanePaths = append(out.PanePaths, p.dir)
		if crew := value(s, p, "crew-name"); crew != "" {
			if sessionhost.CrewName.MatchString(crew) {
				windows[crew]++
				out.Crew = append(out.Crew, crewRow(name, crew, s, p))
			}
			continue
		}
		if found {
			continue
		}
		found = true
		for _, n := range optionNames {
			out.Options[n] = value(s, p, n)
		}
		out.PaneID = string(p.id)
		out.State, out.Reason, out.BellStamp = value(s, p, "state"), value(s, p, "reason"), value(s, p, "bell")
		out.Activity = activity(s, p)
		out.PaneDead, out.ExitStatus, out.Signal, out.DeadTime = p.dead, p.status, p.signal, p.deathTime
		if !p.dead {
			out.Subagents = sessionhost.DecodeSubagents(value(s, p, unprefixed(sessionhost.SubagentsOption)))
		}
	}
	// A name two boats claim is read for neither.
	for _, crew := range slices.Sorted(maps.Keys(windows)) {
		if windows[crew] > 1 {
			out.ClashedCrew = append(out.ClashedCrew, crew)
		}
	}
	out.Crew = slices.DeleteFunc(out.Crew, func(c sessionhost.Crew) bool { return windows[c.Name] > 1 })
	slices.SortFunc(out.Crew, func(a, b sessionhost.Crew) int { return cmp.Compare(a.Name, b.Name) })
	return out, found
}

func crewRow(ship, name string, s *session, p *pane) sessionhost.Crew {
	c := sessionhost.Crew{Session: ship, Name: name, Harness: value(s, p, "harness"), Dir: value(s, p, "dir"),
		Launched: value(s, p, "launched"), State: sessionhost.CrewState(p.dead, value(s, p, "state")),
		PaneID: string(p.id), WindowID: "@" + strconv.Itoa(p.num), LastActivity: activity(s, p)}
	if role := value(s, p, "role"); sessionhost.CrewName.MatchString(role) {
		c.Role = role
	}
	if path := value(s, p, unprefixed(sessionhost.CrewTranscriptOption)); sessionhost.ValidCrewTranscriptPath(path) {
		c.Transcript = path
	}
	if c.State == sessionhost.CrewNeedsYou {
		c.Reason = "unknown"
		if reason := value(s, p, "reason"); sessionhost.SafeToken.MatchString(reason) {
			c.Reason = reason
		}
	}
	if c.State == sessionhost.CrewAnchored {
		c.Signal, c.ExitStatus = p.signal, p.status
	}
	return c
}

func activity(s *session, p *pane) time.Time {
	at, err := time.Parse(time.RFC3339, value(s, p, unprefixed(sessionhost.ActivityOption)))
	if err != nil {
		return time.Time{}
	}
	return at
}

func (h *Host) rows() map[string]sessionhost.Session {
	out := map[string]sessionhost.Session{}
	for name, s := range h.sessions {
		if name == sessionhost.Internal {
			continue
		}
		if r, ok := row(name, s); ok {
			out[name] = r
		}
	}
	return out
}

// publish sends the difference from the last rows, in the tmux host's order; the caller holds mu, and no send blocks.
func (h *Host) publish(events ...sessionhost.Event) {
	if !h.running {
		return
	}
	prev, next := h.listed, h.rows()
	h.listed = next
	for _, name := range slices.Sorted(maps.Keys(next)) {
		s := next[name]
		old, had := prev[name]
		if !had {
			events = append(events, sessionhost.Event{Kind: sessionhost.SessionAdded, Session: name})
		}
		changed := func(option, v string) {
			events = append(events, sessionhost.Event{Kind: sessionhost.OptionChanged, Session: name, Option: option, Value: v})
		}
		for _, n := range optionNames {
			if v := s.Options[n]; v != old.Options[n] {
				changed(n, v)
			}
		}
		if s.State != old.State {
			changed("state", s.State)
		}
		if had && s.PaneDead && !old.PaneDead {
			events = append(events, sessionhost.Event{Kind: sessionhost.PaneDied, Session: name, Status: s.ExitStatus, Signal: s.Signal})
		}
		if had && s.BellStamp != "" && s.BellStamp != old.BellStamp {
			events = append(events, sessionhost.Event{Kind: sessionhost.Bell, Session: name})
		}
	}
	// A lost host closed no ship, so it sends one Reset and no removals.
	if !h.lost {
		for _, name := range slices.Sorted(maps.Keys(prev)) {
			if _, there := next[name]; !there {
				events = append(events, sessionhost.Event{Kind: sessionhost.SessionRemoved, Session: name})
			}
		}
	} else if len(prev) > 0 {
		events = append(events, sessionhost.Event{Kind: sessionhost.Reset})
	}
	for _, ev := range events {
		ev.Socket = socket
		h.send(ev)
	}
}

// send gives a subscriber that dropped an event Lagged before anything later.
func (h *Host) send(ev sessionhost.Event) {
	for ch, sub := range h.subs {
		if sub.lagged {
			select {
			case ch <- sessionhost.Event{Kind: sessionhost.Lagged}:
				sub.lagged = false
			default:
				continue
			}
		}
		select {
		case ch <- ev:
		default:
			sub.lagged = true
		}
	}
}

func (h *Host) Subscribe() (<-chan sessionhost.Event, func()) {
	ch := make(chan sessionhost.Event, subscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[ch] = &subscriber{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, ch)
	}
}

func (h *Host) Snapshot() ([]sessionhost.Session, map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	lost := map[string]bool{}
	if h.lost {
		lost[socket] = true
	}
	return sorted(h.listed), lost
}

func sorted(rows map[string]sessionhost.Session) []sessionhost.Session {
	out := make([]sessionhost.Session, 0, len(rows))
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		out = append(out, rows[name])
	}
	return out
}
