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
	onCommitment  = "abcdef012345"
	offCommitment = "543210fedcba"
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

func TestAutoMergeCampaignLandsItsChildrenAndNoOtherCommitments(t *testing.T) {
	t.Parallel()
	f, g, _ := campaignRig(t, onCommitment)
	nine := layerURL(9)
	for _, url := range []string{prSeven, prNine, nine} {
		g.set(url, readyStatus())
	}
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Drake", campaignChild(offCommitment), prNine)
	f.moorFor(t, "Anson", "", nine)

	f.s.PollMoored(context.Background())

	waitUntil(t, "the child of the auto-merge campaign to be merged", func() bool { return len(g.mergeLog()) > 0 })
	wantMerges(t, g, "pr "+prSeven+" squash")
}

func TestAutoMergeCommitmentWithNoCampaignChildInItsKeyLandsToo(t *testing.T) {
	t.Parallel()
	f, g, _ := campaignRig(t, onCommitment)
	g.set(prSeven, readyStatus())
	f.moorFor(t, "Nelson", "commitment:"+onCommitment, prSeven)

	f.s.PollMoored(context.Background())

	waitUntil(t, "the commitment's ship to be merged", func() bool { return len(g.mergeLog()) > 0 })
}

// A ready ship of a second, always-on commitment proves a poll ran its decisions before the absence is read.
func TestAutoMergeCampaignSwitchIsReadAtEachPoll(t *testing.T) {
	t.Parallel()
	f, g, sw := campaignRig(t, offCommitment)
	g.set(prSeven, readyStatus())
	g.set(prNine, readyStatus())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Control", campaignChild(offCommitment), prNine)

	f.s.PollMoored(context.Background())
	waitUntil(t, "the control campaign's child to be merged", func() bool { return len(g.mergeLog()) > 0 })
	wantMerges(t, g, "pr "+prNine+" squash")

	sw.set(onCommitment)
	f.s.PollMoored(context.Background())
	waitUntil(t, "the already-moored child to be merged once auto-merge is on", func() bool { return len(g.mergeLog()) > 1 })
	wantMerges(t, g, "pr "+prNine+" squash", "pr "+prSeven+" squash")
}

func TestAutoMergeTurnedOffForACampaignStopsItsMooredChildren(t *testing.T) {
	t.Parallel()
	f, g, sw := campaignRig(t, onCommitment, offCommitment)
	g.set(prSeven, pendingStatus())
	g.set(prNine, pendingStatus())
	f.moorFor(t, "Nelson", campaignChild(onCommitment), prSeven)
	f.moorFor(t, "Control", campaignChild(offCommitment), prNine)
	f.s.PollMoored(context.Background())

	sw.set(offCommitment)
	g.set(prSeven, readyStatus())
	g.set(prNine, readyStatus())
	f.s.PollMoored(context.Background())

	waitUntil(t, "the still-on campaign's child to be merged", func() bool { return len(g.mergeLog()) > 0 })
	wantMerges(t, g, "pr "+prNine+" squash")
}
