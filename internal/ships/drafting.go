package ships

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// draftState is what Admiral holds of one drafting ship, in memory only: the ship can rewrite its own pane options
// and anything under $ADMIRAL_HOME, so what it filed is what Admiral followed, not what the ship says.
type draftState struct {
	run      sync.Mutex // serializes reads of the ref, follows and the end item
	mu       sync.Mutex // guards the fields below; never held across a follow
	followed string     // the issue URL followed from this ship's ref
	notice   string
	handled  string // the turn end or end whose ref was last read
	ended    bool
	fleet    string // the launch's fleet and harness: the ship can rewrite its pane options, so these are what Admiral trusts
	harness  string
	first    string    // the first launch stamp, which keeps a later ship that reuses the name apart
	fromChat bool      // launched by AdmiralBot from the chat, so a followed campaign posts its card
	moored   *draftEnd // what the end needs, kept when the ship moors, for a stop that ends it later
}

func draftKey(session, first string) string { return session + "\x00" + first }

// markDrafting records a drafting ship by session and its first launch, so a woken ship stays one and a later ship that reuses the name is not.
// fromChat is a ship AdmiralBot launched from the chat, whose followed campaign posts a card.
func (s *Service) markDrafting(session, first, fleet, harness string, fromChat bool) {
	if harness == "" {
		harness = "claude"
	}
	s.drafters.Store(draftKey(session, first), &draftState{fleet: fleet, harness: harness, first: first, fromChat: fromChat})
}

// IsDrafting is whether the ship of this session and first launch stamp was launched as a drafting ship since Admiral started.
func (s *Service) IsDrafting(session, first string) bool { return s.draftOf(session, first) != nil }

func (s *Service) draftOf(session, first string) *draftState {
	v, ok := s.drafters.Load(draftKey(session, first))
	if !ok {
		return nil
	}
	return v.(*draftState)
}

// view is whether the ship still drafts with no campaign followed, and the line about the last ref it wrote.
func (d *draftState) view() (drafting bool, notice string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.followed == "", d.notice
}

func (s *Service) showDrafting(sh *Ship) {
	if d := s.draftOf(sh.Session, sh.FirstLaunched); d != nil {
		sh.Drafting, sh.DraftingNotice = d.view()
	}
}

// issueLabel is owner/repo#n for an issue URL Admiral can parse, built from the parsed parts so ship-written text never reaches a notice.
func issueLabel(url string) (string, bool) {
	ref, err := campaigns.ParseIssueRef(url)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%s/%s#%d", ref.Owner, ref.Repo, ref.Number), true
}

// applyRef follows the issue a ship wrote, once: a later ref naming another issue is ignored and one the follow refuses
// is shown on the ship. The caller holds d.run.
func (s *Service) applyRef(d *draftState, ship, fleet, line string) {
	if issueRef.FindStringSubmatch(line) == nil || s.FollowDrafted == nil {
		return
	}
	d.mu.Lock()
	followed := d.followed
	d.mu.Unlock()
	if followed != "" {
		if !strings.EqualFold(followed, line) {
			ignored, ok := issueLabel(line)
			kept, _ := issueLabel(followed)
			if ok {
				d.mu.Lock()
				d.notice = fmt.Sprintf("Ignored %s: this ship already follows %s.", ignored, kept)
				d.mu.Unlock()
				s.broadcast()
			}
		}
		return
	}
	id, title, err := s.FollowDrafted(fleet, line)
	d.mu.Lock()
	if err != nil {
		d.notice = err.Error()
	} else {
		d.followed, d.notice = line, ""
	}
	d.mu.Unlock()
	s.broadcast()
	if err == nil && d.fromChat && s.PostFollowingCard != nil {
		// the title is Admiral's read of the issue, never the ship's words
		if err := s.PostFollowingCard(fleet, FollowingCard{Ship: ship, First: d.first, CampaignID: id, Title: title}); err != nil {
			log.Printf("ships: following card for %s: %v", ship, err)
		}
	}
}

// readDraftRef reads and removes what the ship wrote at its campaign-ref since the last read.
func (s *Service) readDraftRef(session string) string {
	dir, ok := s.handDir(session)
	if !ok {
		return ""
	}
	line, _ := readRefLine(filepath.Join(dir, launcher.CampaignRefFile))
	return line
}

// draftTurnKey names the end a drafting ship is at, "" while it works; a new end has a new key.
func (s *Service) draftTurnKey(sess sessionhost.Session, now time.Time) string {
	switch st := status(sess, now); {
	case st == StatusAnchored || st == StatusSailingOff:
		return st
	case st == StatusNeedsYou && reasonOf(sess) == "stop":
		since := sess.Options[sessionhost.OptStopSince]
		s.mu.Lock()
		if tr := s.tracks[sess.Name]; tr != nil && !tr.Since.IsZero() {
			since = tr.Since.UTC().Format(time.RFC3339Nano)
		}
		s.mu.Unlock()
		if since != "" {
			return "stop " + since
		}
	}
	return ""
}

// advanceDrafting reads each drafting ship's ref once at each turn end, at anchoring and at sailing off, so GitHub is
// asked only when the ship wrote something. It runs before the moor and sail-off steps, which would otherwise take the ship first.
func (s *Service) advanceDrafting() {
	now := time.Now()
	for _, sess := range s.sessions() {
		if !sess.IsShip() {
			continue
		}
		d := s.draftOf(sess.Name, firstLaunched(sess.Options))
		if d == nil {
			continue
		}
		key := s.draftTurnKey(sess, now)
		d.mu.Lock()
		skip := key == "" || key == d.handled || d.ended
		if !skip {
			d.handled = key
		}
		d.mu.Unlock()
		if skip {
			continue
		}
		name, fleet := sess.Name, d.fleet
		s.settleWG.Add(1)
		go func() {
			defer s.settleWG.Done()
			d.run.Lock()
			defer d.run.Unlock()
			if line := s.readDraftRef(name); line != "" {
				s.applyRef(d, name, fleet, line)
			}
		}()
	}
}

// draftEnd is what a drafting ship's end needs from the ship while it is still there: the last ref and the conversation binding.
type draftEnd struct {
	d     *draftState
	fleet string
	item  inbox.DraftingEnded
}

// captureDraftEnd is nil unless the ship is a drafting ship with no campaign followed. It reads the binding now, since the
// pane goes with the ship's end. The ref is read when the end is certain, by followEndRef.
func (s *Service) captureDraftEnd(sess sessionhost.Session) *draftEnd {
	d := s.draftOf(sess.Name, firstLaunched(sess.Options))
	if d == nil {
		return nil
	}
	d.mu.Lock()
	skip := d.followed != "" || d.ended
	d.mu.Unlock()
	if skip {
		return nil
	}
	e := &draftEnd{d: d, fleet: d.fleet}
	e.item = inbox.DraftingEnded{Ship: sess.Name, Name: sess.Options["name"], Fleet: d.fleet, Harness: d.harness}
	if e.item.Name == "" {
		e.item.Name = sess.Name
	}
	if raw, cmd, id, ok := s.conversationBinding(sess, d.harness); ok {
		e.item.Transcript, e.item.StartCmd = raw, cmd
		if d.harness == "codex" {
			e.item.Thread, e.item.Dir = id, CheckoutOf(s.placed(sess))
			// The worktree may be removed later, and a link into it then resolves to nothing.
			if real, err := pathid.Resolve(e.item.Dir); err == nil {
				e.item.Dir = real
			}
		}
	}
	return e
}

// followEndRef reads and follows the ref the ship wrote last. It reports whether the ship still has no campaign.
func (s *Service) followEndRef(e *draftEnd) bool {
	e.d.run.Lock()
	defer e.d.run.Unlock()
	if ref := s.readDraftRef(e.item.Ship); ref != "" {
		s.applyRef(e.d, e.item.Ship, e.fleet, ref)
	}
	drafting, _ := e.d.view()
	return drafting
}

// postDraftEnded tells the engineer a drafting ship ended with no campaign followed, once.
func (s *Service) postDraftEnded(e *draftEnd) {
	e.d.run.Lock()
	defer e.d.run.Unlock()
	e.d.mu.Lock()
	skip := e.d.followed != "" || e.d.ended
	e.d.ended = true
	e.d.mu.Unlock()
	if skip {
		return
	}
	if _, err := inbox.WriteDraftingEnded(s.Launcher.Home, e.item); err != nil {
		fmt.Printf("admiral: ship %s: the ended-without-a-campaign item cannot be written: %v\n", e.item.Ship, err)
	}
}

// endDrafted follows the last ref and posts the item off the caller's goroutine: the follow reads GitHub, and the stop route holds the ship lock under a short deadline.
func (s *Service) endDrafted(e *draftEnd) {
	if e == nil {
		return
	}
	s.settleWG.Add(1)
	go func() {
		defer s.settleWG.Done()
		if s.followEndRef(e) {
			s.postDraftEnded(e)
		}
		s.broadcast()
	}()
}

// keepMoored holds what a moored ship's later end needs, since its pane is gone by then.
func (e *draftEnd) keepMoored() {
	e.d.mu.Lock()
	e.d.moored = e
	e.d.mu.Unlock()
}

// mooredDraftEnd is what a moored drafting ship's end posts from, nil for a ship that is not one or has no campaign to follow.
func (s *Service) mooredDraftEnd(session, first string) *draftEnd {
	d := s.draftOf(session, first)
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.followed != "" || d.ended {
		return nil
	}
	return d.moored
}

// dropDrafting ends the drafting record, as a hand to Commodore does: its relaunch carries the first launch stamp.
func (s *Service) dropDrafting(session, first string) { s.drafters.Delete(draftKey(session, first)) }

// conversationBinding is the ship's transcript option and start command, only when the start command binds the option to the conversation it gave the harness.
// A new Codex ship is given no id, so its rollout binds as BindCodex says and the option returned names the bound one.
func (s *Service) conversationBinding(sess sessionhost.Session, harness string) (raw, startCmd, id string, ok bool) {
	if sess.PaneID == "" {
		return "", "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(sess.PaneID)
	raw, rerr := s.readPaneOption(ctx, pane, "transcript")
	cmd, cerr := s.Host.ReadPaneStartCommand(ctx, pane)
	if rerr != nil || cerr != nil {
		return "", "", "", false
	}
	if harness == "codex" {
		src := s.codexSource(func(Ship) (string, error) { return s.readPaneOption(ctx, pane, "rollouts") })
		hook := transcriptfs.HookPath(raw)
		path, id, ok := transcriptfs.BindCodex(s.dockConfig(sess.Options["fleet"], harness), hook, CodexShipOf(s.placed(sess), cmd, src))
		if ok && path != hook {
			raw = "0 bound " + path
		}
		return raw, cmd, id, ok
	}
	_, id, ok = transcriptfs.BindFor(harness, raw, cmd)
	return raw, cmd, id, ok
}

// codexUnprompted is whether no rollout carries the ship's thread, or, with no thread known, its hooks have named none.
func (s *Service) codexUnprompted(sess sessionhost.Session) bool {
	if sess.PaneID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pane := sessionhost.PaneID(sess.PaneID)
	raw, rerr := s.readPaneOption(ctx, pane, "transcript")
	cmd, cerr := s.Host.ReadPaneStartCommand(ctx, pane)
	list, lerr := s.readPaneOption(ctx, pane, "rollouts")
	if rerr != nil || cerr != nil || lerr != nil {
		return false
	}
	sh := CodexShipOf(s.placed(sess), cmd, s.codexSource(func(Ship) (string, error) { return list, nil }))
	if sh.Thread != "" {
		_, found := transcriptfs.FindCodexRollout(s.dockConfig(sess.Options["fleet"], "codex"), sh.Thread)
		return !found
	}
	return transcriptfs.HookPath(raw) == "" && len(sh.Rollouts) == 0
}
