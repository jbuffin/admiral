package shipconv

// A permission stop connects even an unwatched ship: only the server shows a second prompt the first one's hook hides.

import (
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

const permissionStopReason = "notification:permission_prompt"

// reconcileStops keeps the connection past the hook or keystroke that clears the stop, until no prompt is open.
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
		pending, caughtUp := l.reader.PromptsRead()
		switch {
		case live[k] != l.of.launched:
		case pending:
			l.lostAt = time.Time{}
			continue
		case caughtUp:
		default:
			// No prompt is held because nothing is read: give the server this long to be read again.
			if l.lostAt.IsZero() {
				l.lostAt = time.Now()
			}
			if time.Since(l.lostAt) < orDefault(s.stopHold, time.Minute) {
				continue
			}
		}
		s.releaseLocked(k, unstop)
	}
	for k, loc := range stopped {
		l := s.linkLocked(k, loc)
		l.stopped, l.lostAt = true, time.Time{}
	}
}
