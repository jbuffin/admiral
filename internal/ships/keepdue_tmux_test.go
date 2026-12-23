package ships

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
)

// killedHost kills, then holds its caller until released.
type killedHost struct {
	sessionhost.SessionHost
	killed, release chan struct{}
}

func (h killedHost) KillTarget(ctx context.Context, t sessionhost.Target) error {
	err := h.SessionHost.KillTarget(ctx, t)
	close(h.killed)
	<-h.release
	return err
}

// seedKept gives a session the two kinds of entry keep prunes.
func (r *wakeRig) seedKept(t *testing.T, session string) {
	t.Helper()
	r.s.State.SetPosition(session, state.Position{X: 0.4, Y: 0.6})
	if err := r.s.State.SetFirstLaunch(session, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func (r *wakeRig) wantPruned(t *testing.T, session string) {
	t.Helper()
	if _, ok := r.s.State.Position(session); ok {
		t.Errorf("%s still has a position", session)
	}
	if _, ok := r.s.State.FirstLaunch(session); ok {
		t.Errorf("%s still has a first launch", session)
	}
}

func TestAKilledShipsEntriesGoThoughItsRecordOutlivedTheRemovalsPass(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	held := killedHost{r.s.Host, make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(held.release) })
	t.Cleanup(release)
	r.s.Host = held
	pass, _ := r.running(t)
	t.Cleanup(release) // again, so it runs before Run is stopped
	sh := r.mustLaunch(t, nil)
	r.started(t, 1)
	r.seedKept(t, sh.Session)
	pass()
	r.s.State.SetPosition("ghost", state.Position{}) // goes with the next keep, which the kill causes

	killed := make(chan error, 1)
	go func() { killed <- r.s.killShip(context.Background(), sh.Session, false) }()
	<-held.killed
	for i := 0; ; i++ {
		pass()
		if _, ok := r.s.State.Position("ghost"); !ok {
			break
		}
		if i == 20 {
			t.Fatal("no pass handled the session's removal")
		}
	}
	if _, ok := r.s.State.Position(sh.Session); !ok {
		t.Fatal("the position went while the launch record was still there")
	}
	release()
	if err := <-killed; err != nil {
		t.Fatal(err)
	}
	pass()
	r.wantPruned(t, sh.Session)
}

func TestAnEndedShipLostOnATickLeavesNoEntries(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok {
		t.Fatal("no launch record")
	}
	pass()
	// A session that never existed, so no removal is ever announced for it.
	rec.Session, rec.Name, rec.Ended = "ship-gone", "gone", true
	r.s.recordsMu.Lock()
	err := r.s.saveLaunch(rec)
	r.s.recordsMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	r.seedKept(t, rec.Session)
	pass()
	if _, ok := r.launchRecord(t, "gone"); ok {
		t.Fatal("the ended ship's record was not dropped")
	}
	r.wantPruned(t, rec.Session)
}

func TestEntriesARemovedRecordLeftGoOnceTheLaunchUnderWayIsDone(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	pass()
	launching := func(n int) {
		r.s.mu.Lock()
		defer r.s.mu.Unlock()
		r.s.launching = n
	}
	r.seedKept(t, "ship-gone")
	if err := moor.WriteLaunch(r.home, moor.LaunchRecord{Record: moor.Record{Name: "gone", Session: "ship-gone"}}); err != nil {
		t.Fatal(err)
	}
	launching(1)
	r.s.dropLaunch("ship-gone")
	pass()
	if _, ok := r.s.State.FirstLaunch("ship-gone"); !ok {
		t.Fatal("the first launch went during a launch")
	}
	launching(0)
	pass()
	r.wantPruned(t, "ship-gone")
}
