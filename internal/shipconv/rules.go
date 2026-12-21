package shipconv

// Allow rules answering a running Copilot ship's permission prompts, with or without a viewer.

import (
	"context"
	"log"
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
	at             time.Time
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
	fleets := map[string][]allowrules.Rule{}
	for _, sh := range list() {
		if sh.Harness != "copilot" || sh.Status == ships.StatusAnchored || sh.Status == ships.StatusSailingOff || sh.Status == ships.StatusMoored {
			continue
		}
		rules, read := fleets[sh.Fleet]
		if !read {
			all, err := store.List(sh.Fleet)
			if err != nil {
				log.Printf("admiral: allow rules of fleet %s: %v", sh.Fleet, err)
			}
			rules = slices.DeleteFunc(all.Rules, func(r allowrules.Rule) bool { return r.Harness != "copilot" })
			fleets[sh.Fleet] = rules
		}
		if len(rules) == 0 {
			continue
		}
		r := reads[sh.Session]
		if r.launched != sh.Launched {
			r = ruleRead{launched: sh.Launched, repo: launcher.RepoKey(ships.CheckoutOf(sh))}
		}
		if slices.ContainsFunc(rules, func(rule allowrules.Rule) bool { return rule.Repo == r.repo }) {
			every := s.readEvery()
			if r.loc.port == 0 {
				every = min(every, time.Second) // a ship just launched records its session a moment later
			}
			if time.Since(r.at) >= every {
				loc, ok, none := s.locateShip(sh, "")
				if !ok || none {
					loc = where{}
				}
				r.loc, r.at = loc, time.Now()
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
	}
}

// answerByRule allows one prompt once when an allow rule of the ship's fleet covers it, and otherwise leaves it to the person.
func (s *Service) answerByRule(ctx context.Context, l *uiLink, h conversation.AnswerHandle) {
	store, home, ok := s.allowStore()
	if !ok {
		return
	}
	sh, ok := s.shipOf(l.session, false)
	if !ok || sh.Launched+"|" != l.of.launched {
		return
	}
	rules, err := store.For(sh.Fleet, "copilot", launcher.RepoKey(ships.CheckoutOf(sh)))
	if err != nil {
		log.Printf("admiral: allow rules of fleet %s: %v", sh.Fleet, err)
		return
	}
	rule, ok := allowrules.Match(rules, h.PermissionRequest, h.PromptRequest, home, l.session)
	if !ok {
		return
	}
	if s.Ships.EventShip != nil {
		restricted, _, _, err := s.Ships.EventShip(sh.Fleet, l.session)
		if err != nil {
			log.Printf("admiral: ship %s: %s not applied, its launch cannot be read: %v", l.session, rule, err)
			return
		}
		if restricted {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ruleAnswerWait)
	defer cancel()
	switch out := l.reader.Answer(ctx, h.RequestID, conversation.ApproveOnce()); out.Status {
	case conversation.Answered:
		if s.Permissions != nil {
			s.Permissions(l.session, []permlog.Event{{Ev: "card", ID: h.RequestID, Answer: permlog.Allow, Sent: "server", Rule: rule}})
		}
		if s.RuleAnswered != nil && !l.reader.PermissionPending() {
			s.RuleAnswered(l.session)
		}
	case conversation.LostRace:
	default:
		log.Printf("admiral: ship %s: %s left a prompt to you: %s", l.session, rule, out.Reason)
	}
}

// PermissionPending says whether a permission prompt Admiral hasn't answered is open on the ship's server. With no
// attached connection it can't tell, and says yes so a needs-you stop is not cleared on a guess.
func (s *Service) PermissionPending(session string) bool {
	r := s.readerOf(key(session, ""))
	return r == nil || !r.Attached() || r.PermissionPending()
}
