package shipconv

import (
	"cmp"
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/transcriptfs"
)

// retryEvery spaces the look for a transcript a ship does not have yet; each look reads tmux.
const (
	retryEvery = 2 * time.Second
	maxRetry   = time.Minute
)

// follow is one ship's transcript, read only when its size or mtime changes.
type follow struct {
	launched string
	loc      where
	located  bool
	lastTry  time.Time
	retry    time.Duration // the wait before the next look for the transcript
	lastFind time.Time
	path     string
	reader   *conversation.Reader
	size     int64
	mtime    time.Time
	tail     string
	sandbox  ships.Sandbox // zero is no warning
}

// Tails follows the Claude Code, Codex and Copilot ships' transcripts and holds each ship's tail. Other harnesses have no
// conversation adapter, so their tail stays blank and nothing is read for them.
type Tails struct {
	list   func() []ships.Ship
	locate func(session string) (w where, ok, none bool)
	open   func(w where, path string, find bool) (*os.File, os.FileInfo, string, error)

	mu          sync.Mutex
	follows     map[string]*follow
	tails       map[string]string
	seeds       map[string]Seed
	warned      map[string]ships.Sandbox
	sandboxedAt map[string]time.Time
	goos        string
	reads       int // refreshes of a reader, for tests

	pollEvery time.Duration // zero is the production poll; tests set it short
}

// Tails returns the follower of the service's ships; run it with Run and read it with Tail.
func (s *Service) Tails() *Tails {
	return &Tails{list: s.Ships.List, locate: s.locate, open: openAt, pollEvery: s.pollEvery, goos: cmp.Or(s.goos, runtime.GOOS)}
}

// Tail is the ship's last known tail, "" when nothing is readable.
func (t *Tails) Tail(session string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tails[session]
}

// Sandbox is the warning the ship carries while its command sandbox is on, or nil.
func (t *Tails) Sandbox(session string) *ships.Sandbox {
	t.mu.Lock()
	defer t.mu.Unlock()
	if warning, ok := t.warned[session]; ok {
		return &warning
	}
	return nil
}

// Seed is what a ship's transcript says to title it by.
type Seed struct {
	FirstPrompt string // "" until read, and when the reading began past the start
	Title       string // the harness's own name for the session; only Claude Code writes one
}

// Seed is the ship's seed so far; ok is false until its transcript has been read.
func (t *Tails) Seed(session string) (Seed, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.seeds[session]
	return s, ok
}

// Run follows until ctx ends. The ships service sees a changed tail on its own tick.
func (t *Tails) Run(ctx context.Context) {
	tick := time.NewTicker(orDefault(t.pollEvery, pollEvery))
	defer tick.Stop()
	for {
		t.Poll()
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

// Poll follows each ship once, forgets the ships that are gone, and reports whether a tail or a warning changed.
func (t *Tails) Poll() bool {
	live := map[string]ships.Ship{}
	for _, sh := range t.list() {
		if ships.HasConversation(sh.Harness) {
			live[sh.Session] = sh
		}
	}
	t.mu.Lock()
	if t.follows == nil {
		t.follows, t.tails, t.seeds, t.warned = map[string]*follow{}, map[string]string{}, map[string]Seed{}, map[string]ships.Sandbox{}
	}
	for name, f := range t.follows {
		if sh, ok := live[name]; !ok || sh.Launched != f.launched {
			delete(t.follows, name)
			delete(t.tails, name)
			delete(t.seeds, name)
			delete(t.warned, name)
			delete(t.sandboxedAt, name)
		}
	}
	t.mu.Unlock()
	changed := false
	for name, sh := range live {
		t.mu.Lock()
		f := t.follows[name]
		if f == nil {
			f = &follow{launched: sh.Launched}
			t.follows[name] = f
		}
		t.mu.Unlock()
		tail, ok := t.step(f, name)
		if !ok {
			continue
		}
		t.mu.Lock()
		if t.follows[name] == f {
			if t.tails[name] != tail {
				t.tails[name] = tail
				changed = true
			}
			if t.warned[name] != f.sandbox {
				changed = true
				if f.sandbox == (ships.Sandbox{}) {
					delete(t.warned, name)
				} else {
					t.warned[name] = f.sandbox
				}
			}
		}
		t.mu.Unlock()
	}
	return changed
}

// step reads what the transcript gained, if anything. ok is false when the tail and the warning are unchanged.
func (t *Tails) step(f *follow, session string) (tail string, ok bool) {
	if !f.located {
		if f.retry == 0 {
			f.retry = retryEvery
		}
		if time.Since(f.lastTry) < f.retry {
			return "", false
		}
		f.lastTry = time.Now()
		w, found, none := t.locate(session)
		switch {
		case none: // the ship has no conversation of ours; asking again rarely helps
			f.retry = min(f.retry*2, maxRetry)
			return "", false
		case !found:
			return "", false
		}
		f.loc, f.located = w, true
		f.reader = tailReader(w)
	} else if f.loc.harness == "codex" && time.Since(f.lastTry) >= retryEvery {
		// A Codex ship's SessionStart fires again on /new, resume and fork, and records a new rollout.
		f.lastTry = time.Now()
		if w, found, none := t.locate(session); found && !none && w.path != f.loc.path {
			f.loc, f.path, f.size, f.mtime = w, "", 0, time.Time{}
			f.reader = tailReader(w)
		}
	}
	if f.path != "" && !f.mtime.IsZero() {
		if fi, err := os.Lstat(f.path); err == nil && fi.Size() == f.size && fi.ModTime().Equal(f.mtime) {
			return "", false
		}
	}
	find := time.Since(f.lastFind) >= findEvery
	if find {
		f.lastFind = time.Now()
	}
	file, info, p, err := t.open(f.loc, f.path, find)
	if err != nil || file == nil {
		t.setSandboxedAt(f, session, time.Time{})
		if f.tail == "" && f.sandbox == (ships.Sandbox{}) {
			return "", false
		}
		f.tail, f.sandbox, f.size, f.mtime = "", ships.Sandbox{}, 0, time.Time{}
		return "", true
	}
	defer file.Close()
	f.path = p
	t.mu.Lock()
	t.reads++
	t.mu.Unlock()
	if _, err := f.reader.Refresh(file, info); err != nil {
		return "", false
	}
	t.mu.Lock()
	if t.follows[session] == f {
		t.seeds[session] = Seed{FirstPrompt: f.reader.FirstPrompt(), Title: f.reader.Title()}
	}
	t.mu.Unlock()
	// Here and not in Poll: a newer sandboxed call leaves the warning as it was.
	t.setSandboxedAt(f, session, f.reader.SandboxedAt())
	f.size, f.mtime = f.reader.Offset(), info.ModTime()
	tail = conversation.Tail(f.reader.Items())
	sandbox := f.sandbox
	switch {
	case !f.reader.SandboxApplied():
		sandbox = ships.Sandbox{}
	case sandbox == (ships.Sandbox{}):
		sandbox = sandboxWarning(t.goos, f.loc)
	}
	changed := tail != f.tail || sandbox != f.sandbox
	f.tail, f.sandbox = tail, sandbox
	return tail, changed
}

func (t *Tails) setSandboxedAt(f *follow, session string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.follows[session] != f {
		return
	}
	if at.IsZero() {
		delete(t.sandboxedAt, session)
		return
	}
	if t.sandboxedAt == nil {
		t.sandboxedAt = map[string]time.Time{}
	}
	t.sandboxedAt[session] = at
}

// SandboxedAt is when the ship's latest sandboxed tool call was written, zero when there is none.
func (t *Tails) SandboxedAt(session string) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sandboxedAt[session]
}

func tailReader(w where) *conversation.Reader {
	return conversation.NewReader(conversation.Options{Harness: w.harness, Keep: conversation.TailItem, MaxItems: 50, MaxOutput: 1, MaxBytes: 64 << 10})
}

// openAt tries the recorded path, and only when find is set the other project dirs.
func openAt(w where, path string, find bool) (*os.File, os.FileInfo, string, error) {
	if path != "" {
		if f, info, err := transcriptfs.OpenFor(w.harness, w.configDir, path); err == nil {
			return f, info, path, nil
		}
	}
	return w.open(find)
}
