package auth_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

func TestStationGroupARemovalReachesAStationJoinedThroughAMemberWhoHadNotHeard(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	g.join("d", alice)
	g.offline("a", true)
	g.remove("b", "c")
	g.mustAdd("a", "d")
	g.offline("a", false)

	g.later("b")
	g.later("a")

	g.wantListed("d", "once a had passed the removal on", "a", "b")
}

// cleanups records what the removal hooks of station k saw.
type cleanups struct {
	before []bool // whether b was still paired
	after  []string
	fail   int // how many more runs of after fail; negative for all
	ran    chan struct{}
}

func (g *group) hooks(k string) *cleanups {
	g.t.Helper()
	c := &cleanups{ran: make(chan struct{}, 100)}
	g.members[k].extra = []auth.Option{auth.WithRemovalCleanup(func(station string) error {
		c.before = append(c.before, slices.ContainsFunc(g.auth(k).PairedStations(), func(s auth.PairedStation) bool { return s.ID == station }))
		return errors.New("cannot keep the pull requests")
	}, func(station string) error {
		c.after = append(c.after, station)
		defer func() { c.ran <- struct{}{} }()
		if c.fail != 0 {
			c.fail--
			return errors.New("cannot write")
		}
		return nil
	})}
	g.open(k)
	return c
}

func TestStationGroupNoFailingCleanupKeepsARemovedStation(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	c := g.hooks("a")
	c.fail = 1

	g.remove("a", "b")

	g.wantListed("a", "with the cleanup failing", "c")
	if !slices.Equal(c.before, []bool{true}) {
		t.Errorf("b was still paired at the first cleanup = %v, want [true]", c.before)
	}
}

func TestStationGroupACleanupThatFailedRunsAgainUntilItSucceeds(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	c := g.hooks("a")
	c.fail = 1
	g.remove("a", "b")

	g.later("a")
	g.later("a")
	g.open("a")
	g.later("a")

	if want := []string{id("b"), id("b")}; !slices.Equal(c.after, want) {
		t.Errorf("cleanup after the removal ran for %v, want twice for b", c.after)
	}
}

func TestStationGroupARunningStationRetriesAFailedCleanup(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	c := g.hooks("a")
	c.fail = 2
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.auth("a").RunSpreader(ctx)
	}()
	defer func() { cancel(); <-done }()

	g.remove("a", "b")

	for range 3 {
		<-c.ran
	}
}

func TestStationGroupAnUnfinishedRemovalDoesNotTouchTheStationPairedAgain(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	c := g.hooks("a")
	c.fail = -1
	g.remove("a", "b")
	g.settle()
	g.mustAdd("a", "b")
	g.link("a", ref("a", "work"), ref("b", "work"))
	g.settle()
	ran := len(c.after)

	g.later("a")

	if len(c.after) != ran {
		t.Errorf("cleanup ran again for a station paired again: %v", c.after[ran:])
	}
	g.wantLinks("after pairing b again", []string{"a"}, []fleetRef{ref("a", "work"), ref("b", "work")})
}
