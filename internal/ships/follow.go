package ships

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// startedID is the conversation a ship's start command names, "" for none. A pane's start command never changes.
type startedID struct{ pane, id string }

// followedConversation is the conversation the ship's hook says it moved to, "" to keep the one its record holds.
// The ship can write that option, so it is taken only when Resume would accept it and nothing else holds it.
func (s *Service) followedConversation(sess sessionhost.Session, rec moor.LaunchRecord, records []moor.LaunchRecord, sessions []sessionhost.Session) string {
	said := strings.Fields(sess.Options[sessionhost.OptConversation])
	// A record with no id is a launch that chose its own session.
	if len(said) != 3 || rec.Conversation == "" || rec.Launched != sess.Options["launched"] {
		return ""
	}
	id := said[2]
	if id == rec.Conversation || rec.Harness != "claude" && rec.Harness != "copilot" || !launcher.IsConversationID(id) ||
		rec.Restricted || rec.Event || rec.Promoted || s.inOwnCheckout(sess) {
		return ""
	}
	cfg := s.Launcher.Config()
	fleet, _ := cfg.Fleet(rec.Fleet)
	dock, _ := fleet.Harness(rec.Harness)
	configDir := s.dockConfig(rec.Fleet, rec.Harness)
	if configDir == "" || launcher.ArgsRefusal(rec.Harness, dock.Args, rec.ExtraArgs) != "" {
		return ""
	}
	dir := rec.Dir
	if worktree, ok := launcher.WorktreeOf(s.Launcher.Home, sess.Name); ok {
		dir = cmp.Or(resolved(worktree), worktree)
	}
	// Not transcriptfs.Find: a transcript in another project is another directory's conversation.
	if _, _, err := transcriptfs.ResolveFor(rec.Harness, configDir, launcher.ConversationPath(rec.Harness, configDir, dir, id)); err != nil {
		return ""
	}
	if slices.ContainsFunc(records, func(r moor.LaunchRecord) bool { return r.Name != rec.Name && r.Conversation == id }) ||
		s.startedElsewhere(sess.Name, id, sessions) {
		return ""
	}
	return id
}

// inOwnCheckout says the ship runs in a clone Admiral made for it, as only an event or promoted ship does; a
// backfilled record does not say which it is.
func (s *Service) inOwnCheckout(sess sessionhost.Session) bool {
	dir := sess.Options["dir"]
	if filepath.Base(dir) != sess.Name {
		return false
	}
	parent, perr := os.Stat(filepath.Dir(dir))
	checkouts, cerr := os.Stat(filepath.Join(s.Launcher.Home, "checkouts"))
	return perr == nil && cerr == nil && os.SameFile(parent, checkouts)
}

// startedElsewhere says another ship was started with the conversation. A start command that cannot be read counts.
func (s *Service) startedElsewhere(session, id string, sessions []sessionhost.Session) bool {
	for _, other := range sessions {
		if other.Name == session || !other.IsShip() || other.PaneID == "" {
			continue
		}
		pane := other.Options["launched"] + " " + other.PaneID
		started, ok := s.startedIDs[other.Name]
		if !ok || started.pane != pane {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cmd, err := s.Host.ReadPaneStartCommand(ctx, sessionhost.PaneID(other.PaneID))
			cancel()
			if errors.Is(err, sessionhost.ErrPaneGone) {
				continue
			}
			if err != nil {
				return true
			}
			started = startedID{pane: pane}
			started.id, _ = transcriptfs.StartedSession(other.Options["harness"], cmd)
			if s.startedIDs == nil {
				s.startedIDs = map[string]startedID{}
			}
			s.startedIDs[other.Name] = started
		}
		if started.id == id {
			return true
		}
	}
	return false
}

func (s *Service) forgetStartedIDs(sessions []sessionhost.Session) {
	maps.DeleteFunc(s.startedIDs, func(name string, _ startedID) bool {
		return !slices.ContainsFunc(sessions, func(o sessionhost.Session) bool { return o.Name == name })
	})
}
