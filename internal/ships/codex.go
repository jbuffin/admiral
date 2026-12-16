package ships

import (
	"context"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// CodexSource is where a Codex ship's facts are read from.
type CodexSource struct {
	Rollouts func(Ship) (string, error)                    // the ship's rollouts option
	Thread   func(session, launched string) (string, bool) // nil when nothing records threads
	Ships    func() []Ship                                 // every ship with a session
}

// CodexShipOf is what binds a Codex rollout to sh. A thread its start command resumed stands in for a recorded one;
// with neither, an unread rollouts list gives the zero value, which binds nothing.
func CodexShipOf(sh Ship, startCmd string, src CodexSource) transcriptfs.CodexShip {
	c := transcriptfs.CodexShip{Dir: CheckoutOf(sh)}
	c.Launched, _ = time.Parse(time.RFC3339, sh.Launched)
	if src.Thread != nil {
		c.Thread, _ = src.Thread(sh.Session, sh.Launched)
	}
	if c.Thread == "" {
		c.Thread, _ = transcriptfs.StartedSession("codex", startCmd)
	}
	if c.Thread != "" { // only the fallback reads the rest
		return c
	}
	rollouts, err := src.Rollouts(sh)
	if err != nil {
		return transcriptfs.CodexShip{}
	}
	c.Rollouts = sessionhost.ParseRollouts(rollouts)
	// Another Codex in the same checkout writes rollouts a search cannot tell from this ship's.
	c.Shared = slices.ContainsFunc(sh.Crew, func(b CrewBoat) bool {
		return b.Harness == "codex" && transcriptfs.SameDir(b.Dir, c.Dir)
	}) || slices.ContainsFunc(src.Ships(), func(o Ship) bool {
		return o.Session != sh.Session && o.Harness == "codex" && transcriptfs.SameDir(CheckoutOf(o), c.Dir)
	})
	return c
}

// Rollouts is the rollouts option of the ship's pane; a ship with no pane has none.
func (s *Service) Rollouts(ctx context.Context, session string) (string, error) {
	for _, sess := range s.sessions() {
		if sess.Name == session && sess.PaneID != "" {
			return s.readPaneOption(ctx, sessionhost.PaneID(sess.PaneID), "rollouts")
		}
	}
	return "", nil
}

// SessionShips is each ship with a session, with only what places it: its harness, checkout, launch and crew.
func (s *Service) SessionShips() []Ship {
	var out []Ship
	for _, sess := range s.sessions() {
		if sess.IsShip() {
			out = append(out, s.placed(sess))
		}
	}
	return out
}

func (s *Service) placed(sess sessionhost.Session) Ship {
	sh := Ship{Session: sess.Name, Harness: sess.Options["harness"], Dir: sess.Options["dir"], Launched: sess.Options["launched"], Crew: crewBoats(sess.Crew, time.Now())}
	if s.Launcher != nil {
		sh.Worktree, _ = launcher.WorktreeOf(s.Launcher.Home, sess.Name)
	}
	return sh
}

func (s *Service) codexSource(rollouts func(Ship) (string, error)) CodexSource {
	src := CodexSource{Rollouts: rollouts, Ships: s.SessionShips}
	if s.State != nil {
		src.Thread = s.State.CodexThread
	}
	return src
}
