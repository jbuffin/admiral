package sessionhost

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
)

// Every bell counts, not just the first.
func TestBellsAndPaneDeath(t *testing.T) {
	t.Parallel()
	h, _ := testHost(t)
	events, cancel := h.Subscribe()
	defer cancel()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(h.tmux, append([]string{"-S", h.sock}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
	}

	// Each step waits at a gate, so nothing happens before the host has seen the session and the test has set remain-on-exit.
	run("new-session", "-d", "-s", "bell", "sh", "-c", gate(h, "first")+`; printf '\a'; `+gate(h, "second")+`; printf '\a'; `+gate(h, "exit")+`; exit 3`)
	run("set-option", "-p", "-t", "bell:", "remain-on-exit", "on")
	run("new-session", "-d", "-s", "killed", "sh", "-c", gate(h, "kill")+"; kill -KILL $$")
	run("set-option", "-p", "-t", "killed:", "remain-on-exit", "on")
	run("set-option", "-t", "bell:", "@admiral-name", "Bell")
	listed := time.Now().Add(10 * time.Second)
	// Both, or the killed pane could die before the host first sees it, and a death it never watched is no event.
	for len(h.Sessions()) < 2 {
		if time.Now().After(listed) {
			t.Fatal("the host never listed the bell and killed sessions")
		}
		time.Sleep(testPoll)
	}
	signal(t, h, "first")
	signal(t, h, "kill")

	bells, died, signalled := 0, false, false
	deadline := time.After(10 * time.Second)
	for !(bells == 2 && died && signalled) {
		select {
		case ev := <-events:
			switch {
			case ev.Kind == Bell && ev.Session == "bell":
				bells++
				// The next bell waits for this one to be seen, so each is counted on its own.
				if bells == 1 {
					signal(t, h, "second")
				} else if bells == 2 {
					signal(t, h, "exit")
				}
			case ev.Kind == PaneDied && ev.Session == "bell" && ev.Status == 3 && ev.Signal == "":
				died = true
			case ev.Kind == PaneDied && ev.Session == "killed":
				signalled = ev.Signal == "kill" && ev.Status == 0
			}
		case <-deadline:
			t.Fatalf("within 10s: bells = %d (want 2), exit status seen = %v, signal seen = %v", bells, died, signalled)
		}
	}
}

// tmuxRig makes a short-pathed dir for one test's tmux servers and kills them when the test ends.
func tmuxRig(t *testing.T, tmux string) (dir, sock string) {
	t.Helper()
	dir = tmuxtest.Dir(t, "sh")
	sock = filepath.Join(dir, "tmux.sock")
	return dir, sock
}

// testPoll is how often a test host reads when nothing wakes it.
const testPoll = 20 * time.Millisecond

// gate is a shell command that blocks until signal(ch) runs, so a fixture's order doesn't depend on sleeps.
func gate(h *Host, ch string) string {
	return "'" + h.tmux + "' -S '" + h.sock + "' wait-for " + ch
}

func signal(t *testing.T, h *Host, ch string) {
	t.Helper()
	if out, err := exec.Command(h.tmux, "-S", h.sock, "wait-for", "-S", ch).CombinedOutput(); err != nil {
		t.Fatalf("tmux wait-for -S %s: %v\n%s", ch, err, out)
	}
}

// PR CI runs -short and has no tmux.
func needTmux(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs tmux: skipped under -short")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	return tmux
}

func testHost(t *testing.T) (*Host, context.Context) {
	t.Helper()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	h := New(tmux, sock)
	h.pollEvery = testPoll
	ctx := tmuxtest.Go(t, h.Run)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	return h, ctx
}

// tmux can answer before the command sees the cancellation, and then it returns its own reply.
func TestCancelledCommandDoesNotShiftReplies(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	for i := 0; i < 5; i++ {
		dead, cancel := context.WithCancel(context.Background())
		cancel()
		if got, err := h.command(dead, "display-message -p first"); err == nil && (len(got) != 1 || got[0] != "first") {
			t.Fatalf("round %d: a canceled command that was answered got %q, want its own reply [first]", i, got)
		}
		got, err := h.command(ctx, "display-message -p second")
		if err != nil || len(got) != 1 || got[0] != "second" {
			t.Fatalf("round %d: the next command got %q (%v), want its own reply [second]", i, got, err)
		}
		// A list answers once per command; the replies of a canceled list and
		// of the next must each be counted, or SetNeedsYou shifts them.
		if got, err := h.commandList(dead, "display-message -p x", "display-message -p y"); err == nil && (len(got) != 1 || got[0] != "y") {
			t.Fatalf("round %d: a canceled list that was answered got %q, want its last reply [y]", i, got)
		}
		got, err = h.commandList(ctx, "display-message -p a", "display-message -p b")
		if err != nil || len(got) != 1 || got[0] != "b" {
			t.Fatalf("round %d: the list got %q (%v), want the last reply [b]", i, got, err)
		}
		got, err = h.command(ctx, "display-message -p third")
		if err != nil || len(got) != 1 || got[0] != "third" {
			t.Fatalf("round %d: the command after a list got %q (%v), want [third]", i, got, err)
		}
	}
}

func TestParseRowsDistrustsForgedRows(t *testing.T) {
	row := func(name, order string) string {
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0] = name
		for i, n := range optionNames {
			f[fixedFields+i] = "v"
			if n == "order" {
				f[fixedFields+i] = order
			}
		}
		return strings.Join(f, sep)
	}
	known := map[string]bool{"aaa": true, "zeta": true, "split": true}
	got, unreadable := parseRows([]string{
		row("aaa", "1"), row("zeta", "real"), row("zeta", "forged"), // aaa's value planted a second zeta row
		"split" + sep + "short", "stray fragment", row("ghost", "1"),
	}, known)
	if _, ok := got["aaa"]; !ok || len(got) != 1 {
		t.Errorf("readable sessions = %v, want only aaa", got)
	}
	if want := []string{"split", "zeta"}; !slices.Equal(unreadable, want) {
		t.Errorf("unreadable = %v, want %v", unreadable, want)
	}
}

func TestParseRowsReadsASplitShipsConversationFromThePaneThatHasIt(t *testing.T) {
	row := func(name, conversation string) string {
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0] = name
		f[fixedFields+slices.Index(optionNames, OptConversation)] = conversation
		return strings.Join(f, sep)
	}
	got, unreadable := parseRows([]string{
		row("lead", "1 clear a"), row("lead", ""),
		row("late", ""), row("late", "1 clear b"),
		row("both", "1 clear c"), row("both", "2 clear d"),
	}, map[string]bool{"lead": true, "late": true, "both": true})
	if len(unreadable) != 0 {
		t.Errorf("unreadable = %v, want every split ship read", unreadable)
	}
	for name, want := range map[string]string{"lead": "1 clear a", "late": "1 clear b", "both": "1 clear c"} {
		if value := got[name].Options[OptConversation]; value != want {
			t.Errorf("%s holds conversation %q, want %q", name, value, want)
		}
	}
}

func TestAShortRowIsReadAgainAndKeepsItsSession(t *testing.T) {
	reads := 0
	run := func(args ...string) ([]string, error) {
		if args[0] == "list-sessions" {
			return []string{"zinc"}, nil
		}
		reads++
		nonce, _, _ := strings.Cut(args[len(args)-1], sep)
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0] = "zinc"
		if reads == 1 {
			return []string{nonce + sep + strings.Join(f[:5], sep)}, nil // cut short, as a loaded tmux does
		}
		return []string{nonce + sep + strings.Join(f, sep) + sep + nonce}, nil
	}
	got, err := readSessions(run, reapServer)
	if err != nil || len(got) != 1 || got[0].Name != "zinc" {
		t.Errorf("sessions = %+v, %v; want zinc", got, err)
	}
}

// The ship's row can come after its crew's, and a crew row's options differ from the session's.
func TestParseRowsFoldsCrewWithoutLeaking(t *testing.T) {
	row := func(name, crew, state, dead string, opts string) string {
		f := make([]string, fixedFields+len(optionNames)+tailFields)
		f[0], f[1], f[6] = name, dead, state
		if dead == "1" {
			f[2] = "0"
		}
		for i, n := range optionNames {
			f[fixedFields+i] = opts
			if n == "name" {
				f[fixedFields+i] = opts + "-" + n
			}
		}
		tail := fixedFields + len(optionNames)
		f[tail], f[tail+1], f[tail+2] = crew, "%"+name+crew, "@"+name+crew
		if crew == "" {
			f[tail+6] = `[{"id":"a1","type":"Explore","start":"2026-10-24T10:00:00Z"}]`
		}
		return strings.Join(f, sep)
	}
	known := map[string]bool{"ship": true, "orphan": true}
	got, unreadable := parseRows([]string{
		row("ship", "mate", "needs_you", "1", "crewopts"), // crew first, dead, other options
		row("ship", "", "working", "0", "shipopts"),
		row("orphan", "mate", "needs_you", "0", "crewopts"), // its ship window is gone
	}, known)
	if len(unreadable) != 0 {
		t.Errorf("unreadable = %v, want none", unreadable)
	}
	if _, ok := got["orphan"]; ok || len(got) != 1 {
		t.Errorf("sessions = %v, want only ship (a session of crew rows alone is no session)", got)
	}
	s := got["ship"]
	if s.PaneDead || s.State != "working" || s.Options["harness"] != "shipopts" || s.PaneID != "%ship" {
		t.Errorf("ship = %+v, want its own row's fields, none of the crew row's", s)
	}
	if len(s.Crew) != 1 || s.Crew[0].Name != "mate" || s.Crew[0].State != CrewAnchored || s.Crew[0].Harness != "crewopts" {
		t.Errorf("crew = %+v, want mate, anchored, read from its own row", s.Crew)
	}
	if len(s.Subagents) != 1 || s.Subagents[0].ID != "a1" {
		t.Errorf("subagents = %+v, want a1 from the ship's row", s.Subagents)
	}
}

// tmux stops a command list at its first failing command and answers it with one %error,
// so the list's replies are fewer than its commands.
func TestFailedListDoesNotShiftReplies(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	const target = `-t "=nosuchsession:"`
	failing := []string{"set-option -p " + target + " @admiral-reason x", "set-option -p " + target + " @admiral-state y"}
	for i := 0; i < 3; i++ {
		start := time.Now()
		if _, err := h.commandList(ctx, failing...); err == nil {
			t.Fatalf("round %d: a list on a missing session should fail", i)
		}
		if d := time.Since(start); d > 8*time.Second {
			t.Fatalf("round %d: the failed list took %v, want its single %%error at once", i, d)
		}
		got, err := h.command(ctx, "display-message -p after-error")
		if err != nil || len(got) != 1 || got[0] != "after-error" {
			t.Fatalf("round %d: the next command got %q (%v), want [after-error]", i, got, err)
		}
		dead, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := h.commandList(dead, failing...); err == nil {
			t.Fatalf("round %d: a canceled list should report an error", i)
		}
		got, err = h.command(ctx, "display-message -p after-cancel")
		if err != nil || len(got) != 1 || got[0] != "after-cancel" {
			t.Fatalf("round %d: the command after a canceled failing list got %q (%v), want [after-cancel]", i, got, err)
		}
	}
}

func TestShipWithCrewWindow(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(h.tmux, append([]string{"-S", h.sock}, args...)...)
		cmd.Env = h.env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
	}
	run("new-session", "-d", "-s", "ship", "sleep", "60")
	run("set-option", "-t", "=ship:", "@admiral-name", "Ship")
	run("set-option", "-t", "=ship:", "@admiral-harness", "claude")
	run("new-window", "-t", "=ship:", "-n", "mate", "sh", "-c", gate(h, "bell")+`; printf '\a'; sleep 60`) // not -d: the crew window is current
	run("set-option", "-w", "-t", "=ship:mate", "monitor-bell", "on")
	run("set-option", "-w", "-t", "=ship:mate", "@admiral-crew-name", "mate")
	run("set-option", "-w", "-t", "=ship:mate", "@admiral-harness", "codex")
	signal(t, h, "bell")
	if err := h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.SetNeedsYou(ctx, "ship", "stop"); err != nil {
		t.Fatal(err)
	}
	if err := h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	var ship Session
	for _, s := range h.Sessions() {
		if s.Name == "ship" {
			ship = s
		}
	}
	if ship.Options["harness"] != "claude" || ship.State != "needs_you" || len(h.Unreadable()) != 0 {
		t.Fatalf("ship = harness %q state %q, unreadable %v; want claude, needs_you (written to its own pane), none", ship.Options["harness"], ship.State, h.Unreadable())
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		crew, err := ReadCrew(h.tmux, h.sock, "ship")
		if err != nil {
			t.Fatal(err)
		}
		if len(crew) == 1 && crew[0].Name == "mate" && crew[0].State == CrewNeedsYou {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("crew = %+v after 10s, want mate needs_you from its own bell", crew)
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = h.Sync(ctx)
	for _, s := range h.Sessions() {
		if s.Name == "ship" && s.BellStamp != "" {
			t.Errorf("ship BellStamp = %q; the crew boat's bell must not flag the ship", s.BellStamp)
		}
	}
}

func TestACodexCrewBellLeavesWhatAHookWrote(t *testing.T) {
	t.Parallel()
	h, _ := testHost(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(h.tmux, append([]string{"-S", h.sock}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("new-session", "-d", "-s", "ship", "sleep", "60")
	window := run("new-window", "-d", "-P", "-F", "#{window_id}", "-t", "=ship:", "-n", "mate", "sleep", "60")
	run("set-option", "-w", "-t", window, "@admiral-crew-name", "mate")
	run("set-option", "-w", "-t", window, "@admiral-harness", "codex")

	for name, c := range map[string]struct{ state, reason, want string }{
		"a boat that asked for approval": {"needs_you", "permission:Bash", "needs_you permission:Bash"},
		"a boat whose turn ended":        {"idle", "", "idle "},
		"a boat no hook says rests":      {"working", "", "needs_you bell"},
	} {
		run("set-option", "-p", "-t", window, "@admiral-state", c.state)
		run("set-option", "-p", "-t", window, "@admiral-reason", c.reason)
		// Run here rather than by the hook, which runs it in the background with nothing to wait on.
		if out, err := exec.Command(filepath.Join(filepath.Dir(h.sock), "harness", "bell.sh"), h.sock, "ship", window).CombinedOutput(); err != nil {
			t.Fatalf("bell.sh: %v\n%s", err, out)
		}
		got := run("display-message", "-p", "-t", window, "#{@admiral-state} #{@admiral-reason}")
		if got != strings.TrimSpace(c.want) {
			t.Errorf("%s: state and reason = %q, want %q", name, got, strings.TrimSpace(c.want))
		}
	}
}

// A key sent to a boat that never ran a hook must leave it started, or it would read as not started again.
func TestStampPaneActivityMakesABoatStarted(t *testing.T) {
	t.Parallel()
	h, ctx := testHost(t)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(h.tmux, append([]string{"-S", h.sock}, args...)...)
		cmd.Env = h.env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
	}
	run("new-session", "-d", "-s", "ship", "sleep", "60")
	run("set-option", "-t", "=ship:", "@admiral-name", "Ship")
	run("new-window", "-t", "=ship:", "-n", "mate", "sleep", "60")
	run("set-option", "-w", "-t", "=ship:mate", "@admiral-crew-name", "mate")
	boat := func() Crew {
		t.Helper()
		crew, err := ReadCrew(h.tmux, h.sock, "ship")
		if err != nil || len(crew) != 1 {
			t.Fatalf("crew = %+v, err %v; want one boat", crew, err)
		}
		return crew[0]
	}
	before := boat()
	if !before.LastActivity.IsZero() {
		t.Fatalf("LastActivity = %v before any hook, want zero", before.LastActivity)
	}
	at := time.Date(2026, 11, 24, 10, 0, 5, 0, time.UTC)
	if err := h.StampPaneActivity(ctx, before.PaneID, at); err != nil {
		t.Fatal(err)
	}
	if got := boat().LastActivity; !got.Equal(at) {
		t.Errorf("LastActivity = %v, want %v", got, at)
	}
}
