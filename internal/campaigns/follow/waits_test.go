// The rig's own waits end on a signal, and its fake gh holds a read at a gate the test releases.
package follow

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

const rootKey = "acme_widgets_20" // the fake gh's answer key for the parent issue's tree read

// fakeTB is the part of testing.T a wait uses, with a deadline the test picks.
type fakeTB struct {
	testing.TB
	deadline time.Time
	has      bool
	failed   string
}

func (f *fakeTB) Helper()                     {}
func (f *fakeTB) Deadline() (time.Time, bool) { return f.deadline, f.has }
func (f *fakeTB) Fatalf(format string, args ...any) {
	f.failed = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// runWait runs a wait to its end, passing or failing, and gives what it failed with.
func runWait(t *testing.T, f *fakeTB, what string, done <-chan struct{}) string {
	t.Helper()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		await(f, what, done)
	}()
	await(t, "the wait under test to end", ended)
	return f.failed
}

func TestRigWaitFailsAtTheDeadlineNamingWhatNeverHappened(t *testing.T) {
	t.Parallel()
	past := &fakeTB{TB: t, deadline: time.Now(), has: true}
	if got := runWait(t, past, "the lighthouse to blink", make(chan struct{})); !strings.Contains(got, "the lighthouse to blink") {
		t.Errorf("a wait past its deadline failed with %q, want a failure naming what it waited for", got)
	}
}

func TestRigWaitPassesOnWhatAlreadyHappened(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	close(done)
	for name, f := range map[string]*fakeTB{
		"deadline ahead":  {TB: t, deadline: time.Now().Add(time.Hour), has: true},
		"deadline passed": {TB: t, deadline: time.Now(), has: true},
		"no -timeout":     {TB: t},
	} {
		for range 20 { // a select picks at random between two ready cases
			if got := runWait(t, f, "a closed channel", done); got != "" {
				t.Fatalf("%s: waiting on a closed channel failed: %q", name, got)
			}
		}
	}
}

func TestRigWaitGivesUpJustBeforeTheTestDeadline(t *testing.T) {
	t.Parallel()
	deadline := time.Now().Add(time.Hour)
	got := giveUpAt(deadline)
	if !got.Before(deadline) || got.Before(deadline.Add(-time.Minute)) {
		t.Errorf("giveUpAt(%v) = %v, want before the deadline by less than a minute", deadline, got)
	}
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestRigGateHoldsAReadUntilReleased(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	reads := r.gh.rootReads()
	g := r.gh.hold(rootKey)
	if isClosed(g.reached()) {
		t.Fatal("the gate says a read reached it before any started")
	}
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	await(t, "a read to reach the gate", g.reached())
	done := r.readsDone()
	if r.gh.rootReads() != reads+1 || !r.get(c.ID).Reading || isClosed(done) {
		t.Fatalf("held read: %d reads, reading %v, reads done %v; want 1 read under way", r.gh.rootReads()-reads, r.get(c.ID).Reading, isClosed(done))
	}
	g.release()
	await(t, "the released read to finish", done)
	want := r.clock.Now().UTC().Format(time.RFC3339)
	if got := r.get(c.ID); got.Reading || got.ReadErr != "" || got.LastRead != want {
		t.Errorf("after the release reading %v, error %q, last_read %q; want a finished read at %q", got.Reading, got.ReadErr, got.LastRead, want)
	}

	// a released gate stays open: the next read goes straight through
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	await(t, "a read after the release to finish", r.readsDone())
	if got := r.gh.rootReads() - reads; got != 2 {
		t.Errorf("%d reads after the second tick, want 2", got)
	}
}

func TestRigReadsDoneCoversARequestsReadAndItsFollowUp(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	await(t, "an idle service to say its reads are done", r.readsDone())
	reads := r.gh.rootReads()
	r.clock.Advance(2 * time.Minute) // old enough that a launch reads again first
	g := r.gh.hold(rootKey)
	launched := make(chan struct{})
	go func() {
		defer close(launched)
		r.launch(c.ID, map[string]any{"child_url": issURL(21), "harness": "claude", "dir": "/work/x"})
	}()
	await(t, "the launch's read to reach the gate", g.reached())
	done := r.readsDone()
	if isClosed(done) {
		t.Fatal("reads done while the launch's own read is held")
	}
	r.svc.Launched(SourceKey, OrderID(c.ID, issURL(21))) // asks the held read to be followed by another
	g.release()
	await(t, "the launch to answer", launched)
	await(t, "the follow-up read to finish", r.readsDone())
	if got := r.gh.rootReads() - reads; got < 2 || r.reading() {
		t.Errorf("%d reads, reading %v; want the launch's read and its follow-up, all finished", got, r.reading())
	}
}

func TestRigSignalsTheNextShipsList(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.follow(rootURL)
	listed := r.nextList()
	if isClosed(listed) {
		t.Fatal("the ships count as listed before the service was told they changed")
	}
	r.svc.ShipsChanged()
	await(t, "the service to list the ships", listed)
}

func TestRigShipsChangedReturnsOnceTheDiffStartedItsReread(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	r.follow(rootURL)
	r.setShips(ships.Ship{Name: "calm-otter", Status: ships.StatusUnderway, URL: issURL(21)})
	r.shipsChanged()
	g := r.gh.hold(rootKey)
	r.setShips()
	r.shipsChanged()
	if !r.reading() {
		t.Fatal("the child's ship is gone and the diff is done, but no reread is under way")
	}
	await(t, "the reread to reach the gate", g.reached())
	g.release()
	await(t, "the reread to finish", r.readsDone())
}

// ghAlive makes the fake gh, and every child it starts, hold a pipe open; the answer says whether all of them
// are gone.
func ghAlive(t *testing.T, g *fakeGH) (gone func() bool) {
	t.Helper()
	dir := t.TempDir()
	pipe := filepath.Join(dir, "alive")
	if err := mkfifo(pipe, 0o600); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no fifo here:", err)
	} else if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Open(pipe, syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	g.env = append(g.env, "FAKEGH_ALIVE="+pipe)
	return func() bool {
		n, err := syscall.Read(fd, make([]byte, 1))
		return n == 0 && err == nil // end of file: no writer left; EAGAIN while one lives
	}
}

func TestRigGateDiesWithTheGhThatCloseKills(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	gone := ghAlive(t, r.gh)
	g := r.gh.hold(rootKey)
	r.clock.Advance(31 * time.Minute)
	r.svc.Tick()
	await(t, "a read to reach the gate", g.reached())
	// a pipe no process ever opened also reads as end of file
	if gone() {
		t.Fatal("the held gh does not hold the pipe, so gone() after Close would prove nothing")
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		r.svc.Close()
	}()
	await(t, "Close to return while the gate holds a read", closed)
	// a blocker that outlived sh would also hold gh's output open, and Close would sit out github.KillGrace
	if !gone() {
		t.Error("a process of the held gh outlived Close; the gate must block in sh itself or exec into its blocker")
	}
	if got := r.get(c.ID).ReadErr; got != "" {
		t.Errorf("read error after shutdown = %q, want none", got)
	}
}

// shellSleep finds sleep run as a shell command.
var shellSleep = regexp.MustCompile(`(?m)(^|;|&&|\|\||\bthen|\bdo|\$\()\s*sleep\b`)

func TestRigAndTestsNeverSleep(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("test files: %v %v", files, err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "time" && (n.Sel.Name == "Sleep" || n.Sel.Name == "After") {
					t.Errorf("%s: time.%s waits a fixed duration", fset.Position(n.Pos()), n.Sel.Name)
				}
			case *ast.BasicLit:
				if s, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING && shellSleep.MatchString(s) {
					t.Errorf("%s: a script runs sleep", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
}
