package ships

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

// FixOffer is the Fix PR / Fix stack a moored ship is offered: the round's PR, the command the wake sends and each PR's merge problems.
type FixOffer struct {
	PR       string            `json:"pr"`
	Stack    bool              `json:"stack,omitempty"`
	Command  string            `json:"command"`
	Problems []moor.PRProblems `json:"problems"`
}

// fixRound decides the whole-ship fix round for rec from the wake state and answers given. The caller holds no lock.
// A ship with no resume text has one only for a conflict, since Admiral's own prompt asks for nothing else.
func (s *Service) fixRound(rec moor.Record, state moor.WakeState, answers map[string]moor.Status) (moor.FixRound, bool) {
	round, ok := moor.DecideFixRound(moor.WakeInput{Record: rec, State: state, Answers: answers, Reviewers: s.wakeReviewers(rec), Now: time.Now().UTC()})
	conflicting := func(p moor.PRProblems) bool { return p.Conflicts || p.ConflictsWithBase != "" }
	if !moor.ValidResume(rec.Resume) && !slices.ContainsFunc(round.Problems, conflicting) {
		return moor.FixRound{}, false
	}
	return round, ok
}

// resolvePrompt is Admiral's prompt for the next round of a ship with no resume text, on the PRs it opened that are still open.
func resolvePrompt(rec moor.Record, answers map[string]moor.Status) string {
	open := slices.DeleteFunc(slices.Clone(rec.PRs), func(u string) bool { return answers[u].State != "OPEN" || slices.Contains(rec.Reviewing, u) })
	return moor.MooredResolvePrompt(open, moor.Conflicts(open, answers), rec.Round+1)
}

// resolveRound wakes a ship with no resume text with resolvePrompt and the ship context, which no skill is there to read.
func (s *Service) resolveRound(session string, answers map[string]moor.Status, by, pr, wokenVia string, beforeLaunch func(moor.Record, string) (undoFunc, error)) (Ship, *launcher.Error) {
	opts := wakeOpts{noResume: true, bare: true, handPrompt: func(rec moor.Record, doc string) string {
		return resolvePrompt(rec, answers) + "\n\n" + doc
	}}
	return s.wakeWith(opts, session, nil, by, pr, wokenVia, beforeLaunch)
}

func (s *Service) setFix(r moor.Record, fix *FixOffer) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	if !s.stillMoored(r) {
		return
	}
	p := s.polls()[r.Session]
	p.fix = fix
	s.polls()[r.Session] = p
}

// fixHook is the launch hook of a fix round: it decides again from the stored state, and refuses when the round's PR is not the one the prompt names.
func (s *Service) fixHook(pr string) func(moor.Record, string) (undoFunc, error) {
	return s.roundHook(func(rec moor.Record, cur moor.WakeState) (moor.WakeState, string, *launcher.Error) {
		s.mooredMu.Lock()
		answers := maps.Clone(s.mooredPolls[rec.Session].status)
		s.mooredMu.Unlock()
		round, ok := s.fixRound(rec, cur, answers)
		if !ok || round.PR != pr {
			return moor.WakeState{}, "", &launcher.Error{Status: http.StatusConflict, Msg: "the ship's merge problems changed; try again"}
		}
		return round.Next, round.Feedback, nil
	})
}

// fixWake is the Fix PR / Fix stack wake, started by hand: one feedback round on the lowest PR with a merge problem, for the whole ship.
func (s *Service) fixWake(ctx context.Context, session string) (Ship, *launcher.Error) {
	if lerr := s.AwaitHost(ctx); lerr != nil {
		return Ship{}, lerr
	}
	if _, live := s.find(session); live {
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " is live, and only a moored ship can be fixed"}
	}
	rec, lerr := s.wakeable(session, false)
	if lerr != nil {
		return Ship{}, lerr
	}
	state, err := moor.ReadWake(s.Launcher.Home, rec.Name)
	if err != nil {
		return Ship{}, &launcher.Error{Status: http.StatusInternalServerError, Msg: "ship " + session + ": its wake state cannot be read"}
	}
	s.mooredMu.Lock()
	answers := maps.Clone(s.mooredPolls[rec.Session].status)
	s.mooredMu.Unlock()
	round, ok := s.fixRound(rec, state, answers)
	if !ok {
		problem := "problem"
		if !moor.ValidResume(rec.Resume) {
			problem = "conflict"
		}
		return Ship{}, &launcher.Error{Status: http.StatusConflict, Msg: "ship " + session + " has no merge " + problem + " on its open PRs"}
	}
	pr := round.PR
	if !moor.ValidResume(rec.Resume) {
		return s.resolveRound(session, answers, "hand", pr, viaOfCtx(ctx), s.fixHook(pr))
	}
	return s.wake(session, func(rec moor.Record) string { return answerPrompt(rec, pr) }, "hand", pr, viaOfCtx(ctx), s.fixHook(pr))
}

func (s *Service) serveFix(w http.ResponseWriter, r *http.Request) {
	got, lerr := s.fixWake(r.Context(), r.PathValue("session"))
	if lerr != nil {
		writeError(w, lerr.Status, lerr.Msg)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ship": got})
}
