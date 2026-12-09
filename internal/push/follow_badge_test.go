package push_test

// A follower is sent the group's badge count beside this Admiral's attention count.

import (
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jbuffin/admiral/internal/attention"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// groupBadge is the badge of a group whose other stations hold `remote` entries not yet viewed, plus this Admiral's own.
func groupBadge(remote *atomic.Int32) func([]ships.Ship, []inbox.Item) int {
	return func(sh []ships.Ship, items []inbox.Item) int { return attention.Count(sh, items) + int(remote.Load()) }
}

func badgeOf(t *testing.T, m msg) int {
	t.Helper()
	if _, has := m["badge"]; !has {
		t.Fatalf("%v has no badge", m)
	}
	return m.num("badge")
}

func TestFollowSendsTheGroupBadgeBesideTheLocalCountOnEveryMessageKind(t *testing.T) {
	var remote atomic.Int32
	remote.Store(2)
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	conn := r.dial(true)
	r.follow(conn, nil, "")
	first := r.wantNext(conn, "attention")
	if first.num("count") != 0 || badgeOf(t, first) != 2 {
		t.Errorf("first attention %v, want count 0 and badge 2", first)
	}
	r.ask("Dory")
	p := r.wantNext(conn, "push")
	if p.num("attention") != 1 || badgeOf(t, p) != 3 {
		t.Errorf("push %v, want attention 1 and badge 3", p)
	}
	r.w.Ships([]ships.Ship{working("Dory"), working("Nemo")})
	c := r.wantNext(conn, "push_clear")
	if c.num("attention") != 0 || badgeOf(t, c) != 2 {
		t.Errorf("push_clear %v, want attention 0 and badge 2", c)
	}
	r.quiet(conn)
}

func TestAPushNeverCountsAnEntryItsOwnPushHasNotCarried(t *testing.T) {
	var remote atomic.Int32
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	conn := r.dial(true)
	r.follow(conn, nil, "")
	r.wantNext(conn, "attention")
	// The badge comes from the lists the Watcher has processed, not from anything newer.
	r.w.Inbox([]inbox.Item{item(t, "dory", "1", "question", "Q")})
	p := r.wantNext(conn, "push")
	if p.num("attention") != 1 || badgeOf(t, p) != 1 {
		t.Errorf("push %v, want attention 1 and badge 1", p)
	}
}

func TestResetCarriesTheCurrentBadge(t *testing.T) {
	var remote atomic.Int32
	remote.Store(2)
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	r.ask("Dory")
	conn := r.dial(true)
	r.follow(conn, 5, "no-such-boot")
	m := r.wantNext(conn, "push_reset")
	if m.num("attention") != 1 || badgeOf(t, m) != 3 {
		t.Errorf("push_reset %v, want attention 1 and badge 3", m)
	}
}

func TestWhenOnlyTheBadgeMovesFollowersGetAnAttentionMessageWithTheSameCount(t *testing.T) {
	var remote atomic.Int32
	remote.Store(2)
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	r.ask("Dory")
	live := r.dial(true)
	r.follow(live, nil, "")
	r.wantNext(live, "attention")
	remote.Store(0)
	r.f.BadgeMoved()
	m := r.wantNext(live, "attention")
	if m.num("count") != 1 || badgeOf(t, m) != 1 {
		t.Errorf("after the badge moved, got %v, want count 1 and badge 0+1", m)
	}
	r.f.BadgeMoved()
	r.quiet(live)
}

func TestACountAndBadgeAPushAlreadyCarriedAreNotSentAgain(t *testing.T) {
	var remote atomic.Int32
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	live := r.follower()
	r.ask("Dory")
	if p := r.wantNext(live, "push"); badgeOf(t, p) != 1 {
		t.Errorf("push %v, want badge 1", p)
	}
	r.f.BadgeMoved()
	r.quiet(live)
}

func TestAReplayedPushCarriesTheBadgeOfItsOwnTimeAndTheClosingAttentionTheCurrentOne(t *testing.T) {
	var remote atomic.Int32
	remote.Store(2)
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	live := r.dial(true)
	r.follow(live, nil, "")
	r.wantNext(live, "attention")
	r.ask("Dory")
	first := r.wantNext(live, "push")
	boot, _ := first["boot"].(string)
	remote.Store(0)
	r.f.BadgeMoved()
	r.wantNext(live, "attention")

	conn := r.dial(true)
	r.follow(conn, 0, boot)
	p := r.wantNext(conn, "push")
	if badgeOf(t, p) != 3 {
		t.Errorf("replayed push %v, want the badge 3 it carried then", p)
	}
	end := r.wantNext(conn, "attention")
	if end.num("count") != 1 || badgeOf(t, end) != 1 {
		t.Errorf("closing attention %v, want count 1 and badge 1 now", end)
	}
	r.f.BadgeMoved()
	r.quiet(conn)
}

func TestNoBadgeIsSentBeforeTheCountIsKnown(t *testing.T) {
	var remote atomic.Int32
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	r.ready.Store(false)
	conn := r.dial(true)
	r.follow(conn, 5, "no-such-boot")
	reset := r.wantNext(conn, "push_reset")
	if _, has := reset["badge"]; has {
		t.Errorf("reset %v carries a badge before ready", reset)
	}
	r.ask("Dory")
	p := r.wantNext(conn, "push")
	if _, has := p["badge"]; has {
		t.Errorf("push %v carries a badge before ready", p)
	}
	r.f.BadgeMoved()
	r.quiet(conn)
	// Once ready, the badge comes with the count.
	r.ready.Store(true)
	conn = r.dial(true) // the quiet read's deadline closed the first socket
	r.follow(conn, 5, "no-such-boot")
	if m := r.wantNext(conn, "push_reset"); badgeOf(t, m) != 1 {
		t.Errorf("reset %v, want badge 1 once ready", m)
	}
}

// Viewing crosses the attention service and the followers, which only the server's wiring joins; this wires them as it does.
func TestViewingFromACookieOrABearerClientClearsTheFollowersBadgeAndAnItemRaisesIt(t *testing.T) {
	var mu sync.Mutex
	var sh []ships.Ship
	var items []inbox.Item
	svc := &attention.Service{
		Home:  t.TempDir(),
		Ships: func() []ships.Ship { mu.Lock(); defer mu.Unlock(); return append([]ships.Ship(nil), sh...) },
		Items: func() []inbox.Item { mu.Lock(); defer mu.Unlock(); return append([]inbox.Item(nil), items...) },
	}
	r := newFollowRig(t, followOpts{badge: svc.Badge, modules: []server.Module{svc}})
	svc.Hub = r.hub
	svc.Moved = r.f.BadgeMoved
	post := func(token bool) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, r.base+"/api/v1/inbox/viewed", nil)
		if token {
			req.Header.Set("Authorization", "Bearer fake-token-1")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("POST = %d, want 204", res.StatusCode)
		}
	}
	setItems := func(list ...inbox.Item) {
		mu.Lock()
		items = list
		mu.Unlock()
		r.w.Inbox(list)
	}
	live := r.dial(true)
	r.follow(live, nil, "")
	r.wantNext(live, "attention") // the connect message from the attention service
	r.wantNext(live, "attention")
	one := item(t, "dory", "1", "question", "Q")
	setItems(one)
	p := r.wantNext(live, "push")
	if p.num("attention") != 1 || badgeOf(t, p) != 1 {
		t.Fatalf("push %v, want attention 1 and badge 1", p)
	}
	post(false)
	if m := r.wantNext(live, "attention"); m.num("count") != 1 || badgeOf(t, m) != 0 {
		t.Fatalf("after a cookie client viewed, got %v, want count 1 and badge 0", m)
	}
	setItems(one, item(t, "dory", "2", "question", "Q2"))
	if p := r.wantNext(live, "push"); p.num("attention") != 2 || badgeOf(t, p) != 1 {
		t.Fatalf("push %v, want attention 2 and badge 1", p)
	}
	post(true)
	if m := r.wantNext(live, "attention"); m.num("count") != 2 || badgeOf(t, m) != 0 {
		t.Fatalf("after a bearer client viewed, got %v, want count 2 and badge 0", m)
	}
}

func TestAViewDuringTheWatchersCountKeepsTheViewedBadge(t *testing.T) {
	var remote atomic.Int32
	remote.Store(2)
	var calls atomic.Int32
	blocked, release, passDone, moved := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	getter := func(sh []ships.Ship, items []inbox.Item) int {
		v := attention.Count(sh, items) + int(remote.Load())
		if calls.Add(1) == 3 { // the Watcher's pass, counted before the view
			close(blocked)
			<-release
		}
		return v
	}
	r := newFollowRig(t, followOpts{badge: getter})
	r.ask("Dory")
	live := r.follower()
	calls.Store(2)
	go func() { r.w.Ships([]ships.Ship{needsYou("Dory", "question"), working("Nemo")}); close(passDone) }()
	<-blocked
	remote.Store(0)
	go func() { r.f.BadgeMoved(); close(moved) }()
	// Give an unserialized recount the chance to finish and be overwritten by the older count; serialized, it waits for the pass.
	for i := 0; i < 2000; i++ {
		runtime.Gosched()
	}
	close(release)
	<-passDone
	<-moved
	m := r.wantNext(live, "attention")
	if m.num("count") != 1 || badgeOf(t, m) != 1 {
		t.Errorf("after the view, got %v, want count 1 and badge 1", m)
	}
	r.quiet(live)
}

func TestABadgeMoveBetweenTheWatchersSnapshotAndItsPushSendsNothingAhead(t *testing.T) {
	var remote atomic.Int32
	r := newFollowRig(t, followOpts{badge: groupBadge(&remote)})
	live := r.follower()
	r.f.Snapshot([]ships.Ship{needsYou("Dory", "question"), working("Nemo")}, nil)
	remote.Store(1)
	r.f.BadgeMoved()
	r.quiet(live)
}
