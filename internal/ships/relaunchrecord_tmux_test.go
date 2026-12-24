package ships

import (
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

func (r *wakeRig) storedRecord(t *testing.T, sh Ship) moor.LaunchRecord {
	t.Helper()
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatalf("%s has no launch record", sh.Session)
	}
	return rec
}

func fromEvent(q *launcher.Request) {
	withText(q)
	q.FromEvent = true
}

func wantEventMark(t *testing.T, env string) {
	t.Helper()
	if !strings.Contains(env, launcher.EventShipEnv+"=1") {
		t.Errorf("env lacks %s=1: the ship is told it can message AdmiralBot", launcher.EventShipEnv)
	}
}

func TestARelaunchOfAShipAnEventProposedIsStillMarkedAsAnEventShip(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, fromEvent)

	_, env := r.mustRelaunch(t, sh.Session, 2)

	wantEventMark(t, env)
	// The record still carries it for the next loss.
	if !r.storedRecord(t, sh).FromEvent {
		t.Error("the relaunched ship's record lost that an event proposed it")
	}
}

func TestAResumeOfAShipAnEventProposedIsStillMarkedAsAnEventShip(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, fromEvent)
	r.started(t, 1)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)

	if rec := r.post(t, "/api/ships/"+sh.Session+"/resume"); rec.Code != 201 {
		t.Fatalf("POST resume = %d %s, want 201", rec.Code, rec.Body)
	}

	_, env := r.started(t, 2)
	wantEventMark(t, env)
}

func TestARelaunchKeepsWhichPRsTheShipOnlyReviews(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	sh, _ := r.lostShip(t, withText)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.PRs, rec.Reviewing = []string{wakePR}, []string{wakePR} })

	r.mustRelaunch(t, sh.Session, 2)

	// Read before any pass copies the session's options back.
	if got := r.storedRecord(t, sh).Reviewing; !slices.Equal(got, []string{wakePR}) {
		t.Errorf("Reviewing = %q, want the reviewed PR", got)
	}
}
