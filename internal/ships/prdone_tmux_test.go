package ships

// A running ship is told once, when its turn ends, that a PR it carries merged or closed.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/state"
)

func TestARunningShipIsToldOnceWhenItsPRsMergeOrCloseAtTheEndOfItsTurn(t *testing.T) {
	t.Parallel()
	r := newPRRig(t)
	m := newMsgRig(t, r.nextRig)
	hub := seedItems(r.s)
	r.candidates = []string{prSeven, prNine}
	r.mine(prSeven, "OPEN", time.Minute)
	r.mine(prNine, "OPEN", time.Minute)
	r.turn(t, "working", "")
	r.s.PollMoored(context.Background())
	if got := m.statuses(); got != "" {
		t.Fatalf("messages while the PRs are open = %q, want none", got)
	}

	r.gh.set(prSeven, moor.Status{State: "MERGED", MergeCommit: "dc07c5bf9a1e2b3c4d5e6f708192a3b4c5d6e7f8", Author: viewer, Viewer: viewer, CreatedAt: r.launched.Add(time.Minute)})
	r.gh.set(prNine, moor.Status{State: "CLOSED", Author: viewer, Viewer: viewer, CreatedAt: r.launched.Add(time.Minute)})
	r.s.PollMoored(context.Background())
	r.s.PollMoored(context.Background())

	const want = "PR acme/widgets#7 merged as dc07c5bf. PR acme/widgets#9 closed without merging. Do any follow-ups this leaves you."
	m.wantWaitingAndUntyped(t, want)
	if posts := m.chatPosts(); len(posts) != 1 || posts[0].text != want || posts[0].nudge != "" {
		t.Errorf("chat posts = %+v, want the one notice", posts)
	}

	m.endTurn(t)
	m.delivered(t, want)
	if got := m.screen(t); strings.Contains(got, replyLine) {
		t.Errorf("pane = %q, want no reply line: the notice asks for no answer", got)
	}
	r.s.PollMoored(context.Background())
	if msgs := r.s.State.AdmiralBotMessages("saltpaw"); len(msgs) != 1 || msgs[0].Status != state.MessageDelivered {
		t.Errorf("messages after another poll = %+v, want only the one delivered", msgs)
	}
	if n := hub.count(); n != 0 {
		t.Errorf("GitHub calls = %d, want none for a PR notice", n)
	}
}

func TestARunningShipIsNotToldOfAPRThatWasAlreadyMergedWhenFirstPolled(t *testing.T) {
	t.Parallel()
	r := newPRRig(t)
	m := newMsgRig(t, r.nextRig)
	r.candidates = []string{prSeven}
	r.mine(prSeven, "MERGED", time.Minute)
	r.s.PollMoored(context.Background())
	r.s.PollMoored(context.Background())

	if got := m.statuses(); got != "" {
		t.Errorf("messages = %q, want none: no poll saw it open", got)
	}
}
