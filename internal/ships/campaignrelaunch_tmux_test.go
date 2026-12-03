// A wake or a hand is the same ship, so nothing the ship wrote into its options can move the server's launch stamps.
package ships

import (
	"context"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func (r *wakeRig) campaignPoll(t *testing.T) (*mooredFixture, *pollGitHub) {
	t.Helper()
	g := &pollGitHub{method: "squash"}
	r.s.GitHub = func(string) moor.GitHub { return g }
	sw := &switches{}
	sw.set(onCommitment)
	r.s.CampaignAutoMerge = sw.lookup
	return &mooredFixture{s: r.s, home: r.home}, g
}

// mergesAfterRelaunch moors saltpaw with a PR it opened after the relaunch and polls once.
func (r *wakeRig) mergesAfterRelaunch(t *testing.T, f *mooredFixture, g *pollGitHub) {
	t.Helper()
	r.kill(t, "saltpaw")
	st := ownStatus()
	st.CreatedAt = time.Now().Add(time.Hour)
	g.set(prNine, st)
	r.write(t, moor.Record{Name: "Saltpaw", Session: "saltpaw", Fleet: "work", Harness: "claude", Checkout: r.checkout,
		PRs: []string{prNine}, MooredAt: time.Now().UTC().Truncate(time.Second)})
	f.poll()
	wantMerges(t, g)
}

func (r *wakeRig) write(t *testing.T, rec moor.Record) {
	t.Helper()
	if err := moor.Write(r.home, rec); err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()
}

func (r *wakeRig) wantStamps(t *testing.T, session, key string) {
	t.Helper()
	if got := r.s.State.CommitmentKey(session); got != key {
		t.Errorf("commitment key = %q, want %q", got, key)
	}
	if got, ok := r.s.State.FirstLaunch(session); !ok || !got.Equal(firstLaunch) {
		t.Errorf("first launch = %v (%v), want %v", got, ok, firstLaunch)
	}
}

func TestAWakeOfAShipThatForgedItsRoundAndCommitmentDoesNotJoinTheCampaign(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	f, g := r.campaignPoll(t)
	f.launched(t, "saltpaw")
	r.setPaneOption(t, "@admiral-round", "-1")
	r.setPaneOption(t, "@admiral-commitment", campaignChild(onCommitment))
	for _, sess := range r.s.Host.Sessions() {
		r.s.moor(context.Background(), sess, nil)
	}
	r.kill(t, "saltpaw")
	recs, err := moor.List(r.home)
	if err != nil || len(recs) != 1 {
		t.Fatalf("moored records = %+v, %v", recs, err)
	}
	if recs[0].Round != 0 {
		t.Errorf("moored round = %d, want 0 for a forged negative one", recs[0].Round)
	}
	recs[0].Resume = "/commodore resume run-7"
	r.write(t, recs[0])

	if _, lerr := r.s.Wake(context.Background(), "saltpaw", ""); lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	r.wantStamps(t, "saltpaw", "")
	r.mergesAfterRelaunch(t, f, g)
}

func TestAHandOfAShipThatForgedItsRoundAndCommitmentKeepsItsStamps(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{
		"a ship of no campaign":   "",
		"a child of its campaign": campaignChild(controlCommitment),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHandRig(t)
			f, g := r.campaignPoll(t)
			f.launched(t, "saltpaw")
			if err := r.s.State.SetCommitmentKey("saltpaw", key); err != nil {
				t.Fatal(err)
			}
			r.setPaneOption(t, "@admiral-round", "-1")
			r.setPaneOption(t, "@admiral-commitment", campaignChild(onCommitment))
			ref := r.queue(t, `{"kind":"issue"}`)
			writeRef(t, ref, "https://github.com/Acme/Widgets/issues/9\n")
			r.endTurn(t)
			r.started(t, 2)
			waitUntil(t, "the ship relaunched as Commodore", func() bool { return len(r.logged(t, "handed")) > 0 })

			r.wantStamps(t, "saltpaw", key)
			r.mergesAfterRelaunch(t, f, g)
		})
	}
}

// A commitment's ship is launched with its key; the wake carries whatever the record now holds.
func TestAWakeKeepsTheCommitmentKeyTheShipWasFirstLaunchedWith(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	got := r.mustLaunch(t, func(q *launcher.Request) { q.CommitmentKey = campaignChild(controlCommitment) })
	if key := r.s.State.CommitmentKey(got.Session); key != campaignChild(controlCommitment) {
		t.Fatalf("commitment key after the first launch = %q", key)
	}
	if err := r.s.State.SetFirstLaunch(got.Session, firstLaunch); err != nil {
		t.Fatal(err)
	}
	r.kill(t, got.Session)
	r.write(t, moor.Record{Name: got.Name, Session: got.Session, Fleet: "work", Harness: "claude", Model: "opus", Skill: moor.Skill{Kind: "skill", Name: "review"}, Checkout: r.checkout,
		Resume: "/commodore resume run-7", Round: -1, Commitment: campaignChild(onCommitment), MooredAt: time.Now().UTC().Truncate(time.Second)})

	if _, lerr := r.s.Wake(context.Background(), got.Session, ""); lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	r.wantStamps(t, got.Session, campaignChild(controlCommitment))
}

// A relaunch keeps its session name, which only the server can set, whatever its round says.
func TestARelaunchUnderItsOwnNameNeverStampsEvenAtRoundZero(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	if err := r.s.State.SetFirstLaunch("saltpaw", firstLaunch); err != nil {
		t.Fatal(err)
	}
	if _, lerr := r.s.LaunchOrder(r.keyReq(func(q *launcher.Request) {
		q.Name, q.Session, q.CommitmentKey = "Saltpaw", "saltpaw", campaignChild(onCommitment)
	})); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	r.wantStamps(t, "saltpaw", "")
}

func TestAHandReadsAForgedRoundAsZero(t *testing.T) {
	t.Parallel()
	for _, round := range []string{"-1", "-7", "x", "99999999999999999999"} {
		got := handLaunch(sessionhost.Session{Name: "saltpaw", Options: map[string]string{"round": round}}, "id")
		if got.Round != 1 {
			t.Errorf("hand's round from %q = %d, want 1", round, got.Round)
		}
	}
}
