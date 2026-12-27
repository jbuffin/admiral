package shipconv

// A Copilot ship stopped on a permission prompt is connected to, watched or not: only its server shows a second
// prompt that the first one's hook hides.

import (
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

const permissionStopReason = "notification:permission_prompt"

// reconcileStops holds the connection from a permission stop until no prompt is left open, past the hook or
// keystroke that clears the stop.
func (s *Service) reconcileStops(reads map[string]ruleRead) {
	if s.Ships == nil {
		return
	}
	list := s.liveShips
	if list == nil {
		list = s.Ships.List
	}
	stopped, live := map[string]where{}, map[string]string{}
	for _, sh := range list() {
		if sh.Harness != "copilot" || sh.Status == ships.StatusAnchored || sh.Status == ships.StatusSailingOff || sh.Status == ships.StatusMoored || sh.Status == ships.StatusLost {
			continue
		}
		k := key(sh.Session, "")
		live[k] = launchedOf(where{ship: sh})
		if sh.Status != ships.StatusNeedsYou || sh.Reason != permissionStopReason {
			delete(reads, sh.Session)
			continue
		}
		r := reads[sh.Session]
		if r.launched != sh.Launched || time.Since(r.at) >= min(s.readEvery(), time.Second) {
			if r.launched != sh.Launched {
				r = ruleRead{launched: sh.Launched}
			}
			if loc, ok, none := s.locateShip(sh, ""); ok && !none {
				r.loc = loc // a failed read keeps the last good one
			}
			r.at = time.Now()
			reads[sh.Session] = r
		}
		if r.loc.port > 0 {
			stopped[k] = r.loc
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, l := range s.links {
		if _, ok := stopped[k]; ok || !l.stopped {
			continue
		}
		if live[k] != l.of.launched || !l.reader.PermissionPending() {
			s.releaseLocked(k, unstop)
		}
	}
	for k, loc := range stopped {
		s.linkLocked(k, loc).stopped = true
	}
}
