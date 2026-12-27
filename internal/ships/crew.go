package ships

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// ReasonCrew: the ship needs you only because one of its crew boats does.
const ReasonCrew = "crew"

// CrewBoat's Status is what `admiral crew list --json` calls state. Reason is set
// only while needs_you, LastActivity only after the boat's first hook.
type CrewBoat struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	Dir     string `json:"dir"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	// Terminal and StopID are set only on a boat whose prompt only its terminal can answer; StopID is new with each prompt.
	Terminal *TerminalWait `json:"terminal,omitempty"`
	StopID   string        `json:"stop_id,omitempty"`
	Role     string        `json:"role,omitempty"`
	// Access is what the boat may write; LaunchArgs, never nil, is what it was read from.
	Access       string   `json:"access"`
	LaunchArgs   []string `json:"launch_args"`
	Launched     string   `json:"launched"`
	LastActivity string   `json:"last_activity,omitempty"`
	// Conversation: a Claude Code, Codex or Copilot boat with a recorded transcript, a Copilot one also from its launch. The path itself stays off the API.
	Conversation bool `json:"conversation"`
	pane         sessionhost.PaneID
	// ExitCode and ExitSignal are set only on an anchored boat (a signal wins).
	ExitCode   *int    `json:"exit_code,omitempty"`
	ExitSignal *string `json:"exit_signal,omitempty"`
}

// HasConversation is whether Admiral reads a harness's own record.
func HasConversation(harness string) bool {
	return harness == "claude" || harness == "copilot" || harness == "codex"
}

// crewStatus is the boat's status and reason as every reader sees them.
// A live boat with no hook since its launch, past NoHookWait, is stuck before it started: a trust prompt waits for the engineer.
func crewStatus(c sessionhost.Crew, now time.Time) (status, reason string) {
	if c.State == sessionhost.CrewUnderway && c.LastActivity.IsZero() {
		if t, err := time.Parse(time.RFC3339, c.Launched); err == nil && now.Sub(t) >= NoHookWait {
			return sessionhost.CrewNeedsYou, "not_started"
		}
	}
	return c.State, c.Reason
}

// crewBoats never returns nil.
func crewBoats(l []sessionhost.Crew, now time.Time) []CrewBoat {
	out := make([]CrewBoat, 0, len(l))
	for _, c := range l {
		st, reason := crewStatus(c, now)
		b := CrewBoat{Name: c.Name, Harness: c.Harness, Dir: c.Dir, Status: st, Reason: reason, Role: c.Role, Launched: c.Launched,
			Access: c.Access, LaunchArgs: append([]string{}, c.LaunchArgs...),
			Conversation: HasConversation(c.Harness) && c.Transcript != "", pane: sessionhost.PaneID(c.PaneID)}
		b.ExitCode, b.ExitSignal = CrewExit(c)
		if !c.LastActivity.IsZero() {
			b.LastActivity = c.LastActivity.UTC().Format(time.RFC3339)
		}
		out = append(out, b)
	}
	return out
}

// launchRead is what a Copilot boat pane's own launch option says about its conversation.
type launchRead int

const (
	launchNone    launchRead = iota // no option: the hook transcript decides
	launchBound                     // the option names the session the launch gave
	launchUnbound                   // it does not, so no hook transcript is read either
)

// launchedConversations holds a Copilot boat's conversation to its launch record, as the conversation endpoint does.
func (s *Service) launchedConversations(session string, boats []CrewBoat) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for i, b := range boats {
		if b.Harness != "copilot" || b.pane == "" || s.Host == nil {
			continue
		}
		switch s.launchOf(ctx, session, b) {
		case launchBound:
			boats[i].Conversation = true
		case launchUnbound:
			boats[i].Conversation = false
		}
	}
}

// launchOf remembers an answer once it can no longer change; anything else is read again on the next list.
func (s *Service) launchOf(ctx context.Context, session string, b CrewBoat) launchRead {
	boat := session + " " + string(b.pane) + " " + b.Launched
	if known, ok := s.boatReads.Load(boat); ok {
		return known.(launchRead)
	}
	raw, err := s.Host.ReadOwnOption(ctx, b.pane, "transcript")
	if err != nil {
		return launchNone
	}
	if raw == "" {
		if b.Conversation { // a hook ran, so the launch is over and set no option
			s.boatReads.Store(boat, launchNone)
		}
		return launchNone
	}
	startCmd, err := s.Host.ReadPaneStartCommand(ctx, b.pane)
	if err != nil {
		return launchUnbound // as the endpoint binds nothing without it; not kept
	}
	read := launchUnbound
	if _, _, ok := transcriptfs.LaunchRecord(b.Harness, raw, startCmd); ok {
		read = launchBound
	}
	// During the launch the pane has its option before its harness's start command, which names no session.
	if _, started := transcriptfs.StartedSession(b.Harness, startCmd); started {
		s.boatReads.Store(boat, read)
	}
	return read
}

// CrewExit reports 0 too: a crew boat anchors whatever its exit code.
func CrewExit(c sessionhost.Crew) (code *int, sig *string) {
	if c.State != sessionhost.CrewAnchored {
		return nil, nil
	}
	if c.Signal != "" {
		n := strings.TrimPrefix(strings.ToUpper(c.Signal), "SIG")
		return nil, &n
	}
	n := c.ExitStatus
	return &n, nil
}

func crewLive(crew []CrewBoat) int {
	n := 0
	for _, b := range crew {
		if b.Status != sessionhost.CrewAnchored {
			n++
		}
	}
	return n
}

// wireStatus makes an underway ship with a needing crew boat needs_you, since the
// inbox is built from the ship's status. since never uses the clock, which would
// restart the inbox entry's age on every push.
func wireStatus(own string, crew []CrewBoat) (status, reason, since string, ok bool) {
	if own != StatusUnderway {
		return own, "", "", false
	}
	var first time.Time
	for _, b := range crew {
		if b.Status != sessionhost.CrewNeedsYou {
			continue
		}
		ok = true
		stamp := b.LastActivity
		if stamp == "" {
			stamp = b.Launched
		}
		if t, err := time.Parse(time.RFC3339, stamp); err == nil && (first.IsZero() || t.Before(first)) {
			first, since = t, stamp
		}
	}
	if !ok {
		return own, "", "", false
	}
	return StatusNeedsYou, ReasonCrew, since, true
}

// runningSubagents keeps what the classic view lists: subagents and teammates still running.
func runningSubagents(agents []sessionhost.Subagent) []sessionhost.Subagent {
	out := []sessionhost.Subagent{}
	for _, a := range agents {
		if a.End == "" && (a.Kind == "" || a.Kind == sessionhost.KindSubagent || a.Kind == sessionhost.KindTeammate) {
			out = append(out, a)
		}
	}
	return out
}

// crewSignature leaves last_activity out, since every hook restamps it; it rides
// along on the next push.
func crewSignature(sh Ship) string {
	var b strings.Builder
	for _, c := range sh.Crew {
		b.WriteString("|" + c.Name + "=" + c.Status + ":" + c.Reason + ":" + strconv.FormatBool(c.Conversation))
	}
	for _, a := range sh.Agents {
		// A space is in neither a safe token nor a time.
		b.WriteString("|" + a.ID + " " + a.Kind + " " + a.End)
	}
	b.WriteString("|live=" + strconv.Itoa(sh.CrewLive))
	return b.String()
}

func (s *Service) Crew(session string) ([]sessionhost.Crew, bool) {
	sess, ok := s.find(session)
	if !ok {
		return nil, false
	}
	now := time.Now()
	out := make([]sessionhost.Crew, len(sess.Crew))
	for i, c := range sess.Crew {
		c.State, c.Reason = crewStatus(c, now)
		out[i] = c
	}
	return out, true
}

// CrewStatus is the status and reason a crew boat shows everywhere, for readers outside this package.
func CrewStatus(c sessionhost.Crew, now time.Time) (status, reason string) { return crewStatus(c, now) }

// CrewInputSeen ignores the ship's own status: an anchored ship keeps its live crew.
func (s *Service) CrewInputSeen(session, windowID string) (sessionhost.Crew, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	find := func() (sessionhost.Crew, bool) {
		l, _ := s.Crew(session)
		for _, c := range l {
			if c.WindowID == windowID {
				return c, true
			}
		}
		return sessionhost.Crew{}, false
	}
	c, ok := find()
	if !ok {
		return sessionhost.Crew{}, ErrNotFound
	}
	switch c.State {
	case sessionhost.CrewAnchored:
		return c, ErrExited
	case sessionhost.CrewNeedsYou:
		if promptReason(c.Reason) && s.terminalOnly(c.Harness, c.Launched, sessionhost.PaneID(c.PaneID)) {
			return c, nil
		}
		// The stamp goes first: a boat that is working with no stamp would read as not started again.
		if err := s.stampPaneActivity(ctx, c.PaneID, time.Now()); err != nil {
			return sessionhost.Crew{}, err
		}
		opts := sessionhost.StateOptions("", false, "working")
		if err := s.Host.SetOptions(ctx, sessionhost.PaneTarget(sessionhost.PaneID(c.PaneID)), opts); err != nil {
			return sessionhost.Crew{}, err
		}
		_ = s.Host.SyncSession(ctx, session)
		s.broadcast()
		if c, ok = find(); !ok {
			return sessionhost.Crew{}, ErrNotFound
		}
	}
	return c, nil
}

// serveCrewClose closes live or anchored boats; the UI decides when to offer it.
func (s *Service) serveCrewClose(w http.ResponseWriter, r *http.Request) {
	session, name := r.PathValue("session"), r.PathValue("name")
	// Not the request's context: a client that hangs up must not abandon the write.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var boat sessionhost.Crew
	find := func() (sessionhost.Session, bool) {
		sess, ok := s.find(session)
		for _, c := range sess.Crew {
			if c.Name == name {
				boat = c
			}
		}
		return sess, ok
	}
	sess, ok := find()
	if ok && boat.PaneID == "" && sessionhost.CrewName.MatchString(name) {
		// A boat just launched may not be listed yet, and the CLI closes through here.
		_ = s.syncShip(ctx, session)
		sess, ok = find()
	}
	if !ok {
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	if boat.PaneID == "" {
		writeError(w, http.StatusNotFound, "crew boat "+name+" not found")
		return
	}
	switch err := s.Launcher.CloseCrew(ctx, boat); {
	case errors.Is(err, sessionhost.ErrPaneGone):
		writeError(w, http.StatusNotFound, "crew boat "+name+" not found")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.syncShip(ctx, sess.Name)
	s.broadcast()
	s.tellEnded(session, name)
	writeJSON(w, http.StatusOK, map[string]any{"closed": name})
}
