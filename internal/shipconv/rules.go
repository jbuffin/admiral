package shipconv

// Allow rules answering a running Copilot ship's permission prompts, with or without a viewer.

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/allowrules"
	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/ships"
)

const ruleAnswerWait = 10 * time.Second

// ruleRead is what was last read of a ship, so the git and tmux reads are not repeated every tick.
type ruleRead struct {
	launched, repo string
	loc            where
	at, keyed      time.Time // when the ship was last located, and its repo key read
}

func (s *Service) repoKeyOf(sh ships.Ship) string {
	if s.repoKey != nil {
		return s.repoKey(ships.CheckoutOf(sh))
	}
	return launcher.RepoKey(ships.CheckoutOf(sh))
}

func (s *Service) allowStore() (*allowrules.Store, string, bool) {
	if s.Ships == nil || s.Ships.Launcher == nil {
		return nil, "", false
	}
	return allowrules.Open(s.Ships.Launcher.Home), s.Ships.Launcher.Home, true
}

// reconcileRules holds a connection for each running Copilot ship whose fleet has a rule for its repo.
func (s *Service) reconcileRules(reads map[string]ruleRead) {
	store, _, ok := s.allowStore()
	if !ok {
		return
	}
	list := s.liveShips
	if list == nil {
		list = s.Ships.List
	}
	want := map[string]where{}
	fleets, unreadable := map[string][]allowrules.Rule{}, map[string]bool{}
	for _, sh := range list() {
		if sh.Harness != "copilot" || sh.Status == ships.StatusAnchored || sh.Status == ships.StatusSailingOff || sh.Status == ships.StatusMoored || sh.Status == ships.StatusLost {
			continue
		}
		rules, read := fleets[sh.Fleet]
		if !read {
			all, err := store.List(sh.Fleet)
			if err != nil {
				log.Printf("admiral: allow rules of fleet %s: %v", sh.Fleet, err)
				unreadable[sh.Fleet] = true
			}
			rules = slices.DeleteFunc(all.Rules, func(r allowrules.Rule) bool { return r.Harness != "copilot" })
			fleets[sh.Fleet] = rules
		}
		r, seen := reads[sh.Session]
		if unreadable[sh.Fleet] {
			// A dropped connection would leave its next prompt to the person, so a failed read keeps what is held.
			if seen && r.launched == sh.Launched && r.loc.port > 0 {
				want[key(sh.Session, "")] = r.loc
			}
			continue
		}
		if len(rules) == 0 {
			continue
		}
		if !seen || r.launched != sh.Launched {
			r = ruleRead{launched: sh.Launched, repo: s.repoKeyOf(sh), keyed: time.Now()}
		}
		// An empty key is a checkout that could not be resolved, which no rule names.
		ruled := func(rule allowrules.Rule) bool { return r.repo != "" && rule.Repo == r.repo }
		// A failed git call leaves the checkout's path as the key, so a path that no rule names is read again.
		if (r.repo == "" || filepath.IsAbs(r.repo)) && !slices.ContainsFunc(rules, ruled) && time.Since(r.keyed) >= s.readEvery() {
			r.repo, r.keyed = s.repoKeyOf(sh), time.Now()
		}
		if slices.ContainsFunc(rules, ruled) {
			every := s.readEvery()
			if r.loc.port == 0 {
				every = min(every, time.Second) // a ship just launched records its session a moment later
			}
			if time.Since(r.at) >= every {
				if loc, ok, none := s.locateShip(sh, ""); ok && !none {
					r.loc = loc // a failed read keeps the last good one
				}
				r.at = time.Now()
			}
			if r.loc.port > 0 {
				want[key(sh.Session, "")] = r.loc
			}
		}
		reads[sh.Session] = r
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, l := range s.links {
		if _, ok := want[k]; !ok && l.ruled {
			s.releaseLocked(k, unrule)
		}
	}
	for k, loc := range want {
		s.linkLocked(k, loc).ruled = true
	}
}

func (s *Service) releaseRules() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.links {
		s.releaseLocked(k, unrule)
		s.releaseLocked(k, unstop)
	}
}

// answerByRule allows one prompt once when an allow rule of the ship's fleet covers it, and otherwise leaves it to the person.
func (s *Service) answerByRule(ctx context.Context, l *uiLink, h conversation.AnswerHandle) {
	store, home, ok := s.allowStore()
	if !ok {
		return
	}
	sh, ok := s.shipOf(l.session, false)
	if !ok || launchedOf(where{ship: sh}) != l.of.launched {
		return
	}
	rules, err := store.For(sh.Fleet, "copilot", s.repoKeyOf(sh))
	if err != nil {
		log.Printf("admiral: allow rules of fleet %s: %v", sh.Fleet, err)
		return
	}
	rule, ok := allowrules.Match(rules, h.PermissionRequest, h.PromptRequest, h.ApprovalPolicy, home, l.session)
	if !ok {
		return
	}
	if may, err := mayAnswerByRule(s.Ships.EventShip, sh.Fleet, l.session); !may {
		if err != nil {
			log.Printf("admiral: ship %s: %s not applied, its launch cannot be read: %v", l.session, rule, err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ruleAnswerWait)
	defer cancel()
	out := l.reader.Answer(ctx, h.RequestID, conversation.ApproveOnce())
	// Before anything else: a card still showing this prompt must not have its tap typed as keys.
	if id, given, ok := l.reader.ItemOfCall(h.ToolCallID); ok && s.RuleSettled != nil {
		if !given {
			id = idIn(s.liveRoundOf(sh), id)
		}
		s.RuleSettled(l.session, id, h.RequestID, out)
	}
	switch out.Status {
	case conversation.Answered:
		if s.Permissions != nil {
			s.Permissions(l.session, []permlog.Event{{Ev: "card", ID: h.RequestID, Answer: permlog.Allow, Sent: "server", Rule: rule}})
		}
		if s.RuleAnswered != nil && !l.reader.PermissionPending() {
			s.RuleAnswered(l.session)
		}
	case conversation.LostRace:
	default:
		log.Printf("admiral: ship %s: %s was not confirmed as answering a prompt: %s", l.session, rule, out.Reason)
	}
}

// mayAnswerByRule says whether the ship is known not to be a restricted one; the error says why it isn't known.
func mayAnswerByRule(eventShip func(fleet, session string) (bool, bool, string, error), fleet, session string) (bool, error) {
	if eventShip == nil {
		return false, errors.New("nothing tells event ships apart")
	}
	restricted, fromEvent, tier, err := eventShip(fleet, session)
	if err == nil && fromEvent && tier == "" {
		err = errors.New("its trigger record is missing")
	}
	return err == nil && !restricted, err
}

// PermissionPending says whether a permission prompt Admiral hasn't answered is open on the ship's server. With no
// attached connection it can't tell, and says yes so a needs-you stop is not cleared on a guess.
func (s *Service) PermissionPending(session string) bool {
	r := s.readerOf(key(session, ""))
	return r == nil || !r.Attached() || r.PermissionPending()
}
