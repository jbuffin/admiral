package shipconv

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// threadFacts sets where the fake server says thread id runs, and which thread it is a sub-agent of.
func (f *liveFake) threadFacts(id, cwd, parent string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.facts == nil {
		f.facts = map[string]string{}
	}
	f.facts[id] = fmt.Sprintf(`,"cwd":%q,"path":"/elsewhere/rollout-%s.jsonl"`, cwd, id)
	if parent != "" {
		f.facts[id] += fmt.Sprintf(`,"parentThreadId":%q`, parent)
	}
}

// recorded waits for the next thread given to the state store.
func (f *fixture) recorded() string {
	f.t.Helper()
	select {
	case id := <-f.threads.set:
		return id
	case <-time.After(10 * time.Second):
		f.t.Fatal("no Codex thread was recorded within 10s")
		return ""
	}
}

func (f *fixture) wantThread(want string) {
	f.t.Helper()
	if got, ok := f.threads.CodexThread("s", codexLaunched); !ok || got != want {
		f.t.Errorf("recorded thread = %q, %v, want %q", got, ok, want)
	}
}

func TestLiveRecordsOnlyATopLevelThreadInTheShipsDirectory(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]struct{ cwd, parent string }{
		"another directory": {cwd: "/work/elsewhere"},
		"a sub-agent":       {parent: "00000000-0000-4000-8000-0000000000d1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			fake := newLiveFake(t)
			if first.cwd == "" {
				first.cwd = f.dir
			}
			fake.threadFacts(liveThread, first.cwd, first.parent)
			fake.threadFacts(otherThread, f.dir, "")
			f.liveShip(fake, false)
			f.startLive()
			f.serving(fake)

			fake.setLoaded(liveThread, otherThread)
			fake.push(startedFrame(otherThread, ""))
			if got := f.recorded(); got != otherThread {
				t.Fatalf("first thread recorded = %s, want only %s, never the one before it", got, otherThread)
			}
			f.wantThread(otherThread)
		})
	}
}

func TestLiveRecordsNoThreadTheServerDidNotAttachTo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newLiveFake(t)
	fake.threadFacts(liveThread, f.dir, "")
	fake.facts[liveThread] += `,"id":"` + otherThread + `"` // the answer names another thread
	fake.threadFacts(otherThread, f.dir, "")
	f.liveShip(fake, false)
	f.startLive()
	eventually(t, "the thread/resume answer that names another thread", func() bool { return fake.resumes() >= 1 })

	fake.setLoaded(liveThread, otherThread)
	fake.push(startedFrame(otherThread, ""))
	if got := f.recorded(); got != otherThread {
		t.Fatalf("first thread recorded = %s, want only %s, never one the answer did not name", got, otherThread)
	}
}

func TestLiveRecordsTheThreadOfAShipInASymlinkedWorktree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newLiveFake(t)
	fake.threadFacts(liveThread, f.dir, "")
	f.liveShip(fake, false)
	link := filepath.Join(t.TempDir(), "worktree")
	if err := os.Symlink(f.dir, link); err != nil {
		t.Fatal(err)
	}
	fake.running[0].Dir, fake.running[0].Worktree = t.TempDir(), link+"/"
	f.startLive()
	if got := f.recorded(); got != liveThread {
		t.Fatalf("recorded = %s, want %s", got, liveThread)
	}
	f.wantThread(liveThread)
}

// /new moves the server to another thread before the hook records that thread's rollout.
func TestLiveKeepsTheObserverWhenTheThreadMovesAheadOfTheHook(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.svc.pollEvery = time.Hour
	fake := newLiveFake(t)
	fake.threadFacts(liveThread, f.dir, "")
	fake.threadFacts(otherThread, f.dir, "")
	f.liveShip(fake, false)
	old := filepath.Join(f.codex, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+liveThread+".jsonl")
	f.writeRollout(old, codexLines(1, 1))
	f.setOption("s", "startup", old)

	// reconcile is called by hand, so the pass after the move happens when the test says.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	observing := func() *observer {
		f.svc.mu.Lock()
		defer f.svc.mu.Unlock()
		return f.svc.observers["s"]
	}
	f.svc.reconcile(ctx, map[string]liveRead{})
	f.serving(fake)
	if got := f.recorded(); got != liveThread {
		t.Fatalf("recorded = %s, want %s", got, liveThread)
	}
	v := dial(t, serve(t, f))
	v.send("conversation_open", "s")
	v.opened("s")
	before := observing()

	// The old thread stays the most recently updated, so an observer that forgot the move would go back to it.
	fake.setLoaded(otherThread, liveThread)
	fake.push(startedFrame(otherThread, ""))
	if m := v.next("the new thread's conversation"); len(texts(m)) != 1 || texts(m)[0] != "hello from "+otherThread {
		t.Fatalf("after /new = %v, want the new thread's history", m)
	}
	if got := f.recorded(); got != otherThread {
		t.Fatalf("recorded after /new = %s, want %s", got, otherThread)
	}

	f.svc.reconcile(ctx, map[string]liveRead{})
	if observing() != before {
		t.Fatal("the observer was replaced while the hook still names the old rollout")
	}
	fake.push(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"msg-n","text":"on the new thread","phase":"final_answer"},"threadId":"` + otherThread + `","turnId":"t2"}}`)
	if m := v.next("the new thread's message"); m["reset"] == true || len(texts(m)) != 1 || texts(m)[0] != "on the new thread" {
		t.Errorf("push = %v, want the new thread's message with no reset", m)
	}
	if got := fake.resumedThreads(); len(got) != 2 || got[1] != otherThread {
		t.Errorf("resumed %v, want the first thread, then the new one only", got)
	}

	// The new thread's first prompt fires the hook.
	moved := f.threadRollout(otherThread)
	f.writeRollout(moved, codexLines(1, 1))
	f.setOption("s", "startup", moved)
	if w, ok, none := f.svc.locate("s"); !ok || none || w.path != moved || w.id != otherThread {
		t.Errorf("after the hook caught up, the view binds %q %q, want the new thread's rollout", w.path, w.id)
	}

	fake.push(startedFrame("00000000-0000-4000-8000-0000000000c3", `,"source":{"subAgent":{"thread_spawn":{}}}`))
	fake.push(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"msg-after","text":"after the sub-agent","phase":"final_answer"},"threadId":"` + otherThread + `","turnId":"t2"}}`)
	v.next("the message after the sub-agent's frame")
	f.wantThread(otherThread)
}
