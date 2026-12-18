// Auto-merge for a moored ship through its campaign commitment, with the ship's own switch off.
package ships

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

const (
	onCommitment      = "abcdef012345"
	controlCommitment = "543210fedcba"
)

// campaignChild is a campaign child's launch key: the URL after the id holds colons of its own.
func campaignChild(id string) string {
	return "commitment:" + id + ":https://github.com/acme/widgets/issues/21"
}

func (f *mooredFixture) moorFor(t *testing.T, name, key, pr string) {
	t.Helper()
	rec := moor.Record{Name: name, Session: strings.ToLower(name), Fleet: "work", Harness: "claude", Checkout: "/src/widgets",
		PRs: []string{pr}, Commitment: key, MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := moor.Write(f.home, rec); err != nil {
		t.Fatal(err)
	}
	f.launched(t, rec.Session)
	if err := f.s.State.SetCommitmentKey(rec.Session, key); err != nil {
		t.Fatal(err)
	}
}

// switches stands in for the ledger: the fleet's open commitments with auto-merge on.
type switches struct {
	mu sync.Mutex
	on map[string]bool
}

func (s *switches) set(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.on = map[string]bool{}
	for _, id := range ids {
		s.on[id] = true
	}
}

func (s *switches) lookup(fleet string) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	if fleet == "work" {
		for id := range s.on {
			out[id] = true
		}
	}
	return out
}

func campaignRig(t *testing.T, on ...string) (*mooredFixture, *pollGitHub, *switches) {
	t.Helper()
	g := &pollGitHub{method: "squash"}
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	sw := &switches{}
	sw.set(on...)
	f.s.CampaignAutoMerge = sw.lookup
	return f, g, sw
}

func ownPending() moor.Status {
	st := pendingStatus()
	own := ownStatus()
	st.Author, st.Viewer, st.CreatedAt = own.Author, own.Viewer, own.CreatedAt
	return st
}

func TestAutoMergeCampaignLandsItsChildrenAndNoOtherCommitments(t *testing.T) {
	t.Parallel()
	f, g, _ := campaignRig(t, onCommitment)
	nine := layerURL(9)
	for _, url := range []string{prSeven, prNine, nine} {
		g.set(url, ownStatus())
	}
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Drake", campaignChild(controlCommitment), prNine)
	f.moorFor(t, "Anson", "", nine)

	f.poll()
	wantMerges(t, g, "pr "+prSeven+" squash")
}

// poll runs one pass and waits for the merges it started, so a merge that should not happen is seen.
func (f *mooredFixture) poll() {
	f.s.PollMoored(context.Background())
	f.s.landings.Wait()
}

func TestAutoMergeCampaignSwitchIsReadAtEachPoll(t *testing.T) {
	t.Parallel()
	f, g, sw := campaignRig(t, controlCommitment)
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Control", campaignChild(controlCommitment), prNine)

	f.poll()
	wantMerges(t, g, "pr "+prNine+" squash")

	sw.set(onCommitment)
	f.poll()
	wantMerges(t, g, "pr "+prNine+" squash", "pr "+prSeven+" squash")
}

func TestAutoMergeTurnedOffForACampaignStopsItsMooredChildren(t *testing.T) {
	t.Parallel()
	f, g, sw := campaignRig(t, onCommitment, controlCommitment)
	g.set(prSeven, ownPending())
	g.set(prNine, ownPending())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Control", campaignChild(controlCommitment), prNine)
	f.poll()

	sw.set(controlCommitment)
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	f.poll()
	wantMerges(t, g, "pr "+prNine+" squash")
}

func TestAutoMergeCampaignLandsNoPullRequestTheChildDidNotOpen(t *testing.T) {
	t.Parallel()
	f, g, _ := campaignRig(t, onCommitment)
	eight := layerURL(8)
	theirs, older := ownStatus(), ownStatus()
	theirs.Author = "someone-else"
	older.CreatedAt = firstLaunch.Add(-time.Hour)
	g.set(prSeven, theirs)
	g.set(prNine, older)
	g.set(eight, ownStatus())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Drake", campaignChild(onCommitment), prNine)
	f.moorFor(t, "Control", campaignChild(onCommitment), eight)

	f.poll()
	wantMerges(t, g, "pr "+eight+" squash")
}

func TestAutoMergeCampaignHoldsAChildWhoseChecksAreNotPassed(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]moor.Status{
		"a check failing":       withChecks("FAILURE", "UNSTABLE"),
		"a check still running": withChecks("PENDING", "CLEAN"),
	} {
		t.Run(name, func(t *testing.T) {
			f, g, _ := campaignRig(t, onCommitment)
			g.set(prSeven, held)
			g.set(prNine, ownStatus())
			f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
			f.moorFor(t, "Control", campaignChild(onCommitment), prNine)

			f.poll()
			wantMerges(t, g, "pr "+prNine+" squash")

			g.set(prSeven, ownStatus())
			g.set(prNine, ownPending()) // the fake leaves a merged PR open
			f.poll()
			wantMerges(t, g, "pr "+prNine+" squash", "pr "+prSeven+" squash")
		})
	}
}

// The record's key comes from a session option the ship itself can set.
func TestAutoMergeCampaignIgnoresAKeyTheShipClaimsForItself(t *testing.T) {
	t.Parallel()
	f, g, _ := campaignRig(t, onCommitment, controlCommitment)
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	if err := f.s.State.SetCommitmentKey("nelson", ""); err != nil {
		t.Fatal(err)
	}
	f.moorFor(t, "Control", campaignChild(controlCommitment), prNine)

	f.poll()
	wantMerges(t, g, "pr "+prNine+" squash")
}
