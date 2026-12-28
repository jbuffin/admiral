package ships

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/keymap"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/outcomes"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// ReturnPrompt leaves the clean-up to the ship: Admiral never decides what a run left behind.
const ReturnPrompt = "Return to port: this run is over and Admiral will stop this session when your turn ends. " +
	"Clean up after yourself first: anything you started or set up for this run that should not outlive it. " +
	"Do not start new work."

// serveReturn starts Return to port: the ship gets the clean-up prompt once its turn has ended, and is stopped once the
// turn that prompt starts has ended too.
func (s *Service) serveReturn(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	sess, ok, err := s.findOne(session)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if !ok {
		if _, moored := s.mooredRecord(session); moored {
			writeError(w, http.StatusConflict, "ship "+session+" is moored: it has no session to clean up")
			return
		}
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
		return
	}
	st := status(sess, time.Now())
	exited := st == StatusAnchored || st == StatusSailingOff
	moored, ok := moorWanted(w, r)
	if !ok {
		return
	}
	if moored && !exited {
		s.serveMoor(w, r, sess)
		return
	}
	switch {
	case exited:
		writeError(w, http.StatusConflict, "ship "+session+" has exited: stop it instead")
		return
	case sess.Options[sessionhost.OptReturning] != "":
		writeJSON(w, http.StatusOK, map[string]any{"returning": true})
		return
	case s.beingHanded(sess):
		writeError(w, http.StatusConflict, "ship "+session+" is being handed to Commodore: it cannot also return to port")
		return
	case s.carriesPRs(sess):
		writeError(w, http.StatusConflict, "ship "+session+" carries a PR: it returns to port once its PRs are merged")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.setSessionOptions(ctx, session, map[string]string{sessionhost.OptReturning: "queued"}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.record(outcomes.Record{Ship: session, Event: "returning", Fields: withVia(nil, viaOf(r))}, nil)
	_ = s.syncShip(ctx, session)
	s.broadcast()
	s.advanceReturns()
	writeJSON(w, http.StatusOK, map[string]any{"returning": true})
}

// advanceReturns moves each returning ship whose own turn has ended one step: a queued ship gets the clean-up prompt,
// and a ship that already had it is stopped.
func (s *Service) advanceReturns() {
	for _, sess := range s.sessions() {
		step := sess.Options[sessionhost.OptReturning]
		if !sess.IsShip() || step == "" || status(sess, time.Now()) != StatusNeedsYou || reasonOf(sess) != "stop" {
			continue
		}
		if _, busy := s.returning.LoadOrStore(sess.Name, true); busy {
			continue
		}
		s.settleWG.Add(1)
		go func(name, step string) {
			defer s.settleWG.Done()
			defer s.returning.Delete(name)
			if step == "sent" {
				if sess.Options["round"] != "" {
					s.endMooring(sess) // its PRs are done, so its round ends sailed, not anchored by the stop
				}
				if s.stopShip(name, map[string]any{"returned": true}) == nil {
					// The session is gone, so its worktree is no longer a harness's cwd; the branch stays.
					if home, _, _, ok := s.shipFiles(name); ok {
						launcher.RemoveWorktree(home, name, sess.Options["dir"])
					}
				}
				return
			}
			s.sendReturnPrompt(name)
		}(sess.Name, step)
	}
}

// advanceScouts stops each scout whose own turn has ended: it has said what it found, and nothing carries it on.
// The stop reads as sailed, so a scout never anchors or moors by it.
func (s *Service) advanceScouts() {
	for _, sess := range s.sessions() {
		if !sess.IsShip() || sess.Options["scout"] == "" || sess.PaneDead || status(sess, time.Now()) != StatusNeedsYou || reasonOf(sess) != "stop" {
			continue
		}
		if _, busy := s.returning.LoadOrStore(sess.Name, true); busy {
			continue
		}
		s.settleWG.Add(1)
		go func(name string) {
			defer s.settleWG.Done()
			defer s.returning.Delete(name)
			_ = s.stopShip(name, map[string]any{"scout": true})
		}(sess.Name)
	}
}

// sendReturnPrompt types the prompt, then marks the pane working before it marks the prompt sent, so no pass sees a
// sent ship still at the stop the prompt ended.
func (s *Service) sendReturnPrompt(name string) {
	opened := s.copilotStopBefore(name)
	_, typed, err := s.TypeResume(name, ReturnPrompt)
	if errors.Is(err, keymap.ErrUnconfirmed) {
		// Marked sent, a ship still at this stop would be stopped and its worktree removed.
		s.noteUnsent(name, "Return to port", err)
		s.cancelReturn(name, err)
		return
	}
	if !typed {
		if errors.Is(err, keymap.ErrHeld) {
			s.noteHeldReturn(name, err)
		}
		return // the next pass tries again while the turn is still over
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !opened(ctx) {
		_ = s.setShipWorking(ctx, name)
	}
	_ = s.setSessionOptions(ctx, name, map[string]string{sessionhost.OptReturning: "sent"})
	_ = s.Host.SyncSession(ctx, name)
	s.broadcast()
}

// noteHeldReturn says why the ship is still returning, once: every pass tries the prompt again.
func (s *Service) noteHeldReturn(name string, why error) {
	const what = "Return to port"
	if sess, ok := s.find(name); ok && sess.Options[sessionhost.OptUnsent] != what+": "+why.Error() {
		s.noteUnsent(name, what, why)
	}
}

// cancelReturn takes the ship off its return, so the prompt is not typed again.
func (s *Service) cancelReturn(name string, why error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fmt.Fprintf(s.log(), "admiral: ship %s: its return to port is canceled: %v\n", name, why)
	_ = s.setSessionOptions(ctx, name, map[string]string{sessionhost.OptReturning: ""})
	_ = s.Host.SyncSession(ctx, name)
	s.broadcast()
}

// returnMerged wakes a moored ship whose PRs are all done, at least one merged, with its resume text and the clean-up
// prompt, already marked sent so it is stopped when that turn ends. False means the ship sails off without it.
func (s *Service) returnMerged(r moor.Record, reason string, prs []moor.PR) bool {
	got, lerr := s.wake(r.Session, func(rec moor.Record) string { return rec.Resume + " " + ReturnPrompt }, "return", "", "", nil)
	if lerr != nil {
		if lerr.Wait != "" {
			return true // still moored: the next poll tries again
		}
		if lerr.Cause == launcher.CauseRiskUnaccepted {
			fmt.Fprintf(s.log(), "admiral: ship %s: its return to port is held until the fleet accepts %s's risks\n", r.Name, config.HarnessName(r.Harness))
			return true
		}
		fmt.Fprintf(s.log(), "admiral: ship %s: cannot wake it to return to port, so it sails off: %s\n", r.Name, lerr.Msg)
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.setSessionOptions(ctx, got.Session, map[string]string{sessionhost.OptReturning: "sent"}); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: woken to return to port but not marked returning: %v\n", r.Name, err)
	}
	final := make([]map[string]string, 0, len(prs))
	for _, p := range prs {
		final = append(final, map[string]string{"url": p.URL, "state": p.State})
	}
	s.record(outcomes.Record{Ship: got.Session, Event: "unmoored", Fields: map[string]any{"reason": reason, "prs": final, "returning": true}}, nil)
	s.record(outcomes.Record{Ship: got.Session, Event: "returning"}, nil)
	_ = s.syncShip(ctx, got.Session)
	s.broadcast()
	return true
}
