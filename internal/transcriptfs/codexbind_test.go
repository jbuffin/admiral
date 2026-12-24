package transcriptfs_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/transcriptfs"
)

const (
	mineID  = "01a1cc45-4c41-7913-b762-947f749d8821"
	otherID = "01a1cc45-4c41-7913-b762-947f749d8822"
	thirdID = "01a1cc45-4c41-7913-b762-947f749d8823"
)

var launch = time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)

type meta struct {
	id, cwd, parent, forked, kind string
	at                            time.Time
	padding                       int
}

// codexWorld is a Codex home and the directory its ship runs in.
type codexWorld struct {
	t          *testing.T
	home, work string
}

func newCodexWorld(t *testing.T) codexWorld {
	t.Helper()
	real := func() string {
		d, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	return codexWorld{t, real(), real()}
}

func (w codexWorld) path(day, id string) string {
	return filepath.Join(w.home, "sessions", filepath.FromSlash(day), "rollout-"+strings.ReplaceAll(day, "/", "-")+"T15-22-11-"+id+".jsonl")
}

// rollout writes the rollout of thread id in day's folder, its first line as m changes it.
func (w codexWorld) rollout(day, id string, m meta) string {
	w.t.Helper()
	if m.id == "" {
		m.id = id
	}
	if m.cwd == "" {
		m.cwd = w.work
	}
	if m.kind == "" {
		m.kind = "session_meta"
	}
	if m.at.IsZero() {
		m.at = launch.Add(time.Minute)
	}
	payload := map[string]any{"session_id": m.id, "id": m.id, "timestamp": m.at.Format("2006-01-02T15:04:05.000Z"), "cwd": m.cwd,
		"base_instructions": map[string]any{"text": strings.Repeat("x", m.padding)}}
	if m.parent != "" {
		payload["parent_thread_id"] = m.parent
	}
	if m.forked != "" {
		payload["forked_from_id"] = m.forked
	}
	b, err := json.Marshal(map[string]any{"timestamp": "2026-11-11T20:20:56.701Z", "type": m.kind, "payload": payload})
	if err != nil {
		w.t.Fatal(err)
	}
	p := w.path(day, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, '\n'), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w codexWorld) ship() transcriptfs.CodexShip {
	return transcriptfs.CodexShip{Dir: w.work, Launched: launch, Zone: time.UTC}
}

func (w codexWorld) wantBound(hook string, sh transcriptfs.CodexShip, path, id string) {
	w.t.Helper()
	gotPath, gotID, ok := transcriptfs.BindCodex(w.home, hook, sh)
	if !ok || gotPath != path || gotID != id {
		w.t.Errorf("BindCodex = %q, %q, %v, want %q, %q", gotPath, gotID, ok, path, id)
	}
}

func (w codexWorld) wantNone(hook string, sh transcriptfs.CodexShip) {
	w.t.Helper()
	if path, id, ok := transcriptfs.BindCodex(w.home, hook, sh); ok {
		w.t.Errorf("BindCodex = %q, %q, want none", path, id)
	}
}

const day = "2026/11/11"

func TestCodexBindsTheHookPathOfTheRecordedThreadOnly(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t)
	mine, other := w.rollout(day, mineID, meta{}), w.rollout(day, otherID, meta{})
	sh := w.ship()
	sh.Thread = mineID
	w.wantBound(mine, sh, mine, mineID)

	// Another thread's path binds nothing, and the rollouts list and search don't stand in for a recorded thread.
	sh.Rollouts = []string{other}
	w.wantNone(other, sh)
}

func TestCodexRefusesARolloutThatIsNotTheShips(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(w codexWorld) string{
		"another directory": func(w codexWorld) string { return w.rollout(day, otherID, meta{cwd: "/work/elsewhere"}) },
		"another id inside": func(w codexWorld) string { return w.rollout(day, otherID, meta{id: thirdID}) },
		"no session_meta":   func(w codexWorld) string { return w.rollout(day, otherID, meta{kind: "event_msg"}) },
		"a first line over the cap": func(w codexWorld) string {
			return w.rollout(day, otherID, meta{padding: 8 << 20})
		},
		"outside sessions": func(w codexWorld) string {
			p := w.rollout(day, otherID, meta{})
			out := filepath.Join(w.home, filepath.Base(p))
			if err := os.Rename(p, out); err != nil {
				w.t.Fatal(err)
			}
			return out
		},
		"a fifo": func(w codexWorld) string {
			p := w.path(day, otherID)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				w.t.Fatal(err)
			}
			if err := mkfifo(p, 0o600); errors.Is(err, errors.ErrUnsupported) {
				w.t.Skip("no fifo here:", err)
			} else if err != nil {
				w.t.Fatal(err)
			}
			return p
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCodexWorld(t)
			good := w.rollout("2026/11/12", mineID, meta{padding: 64 << 10}) // as long as real instructions get
			bad := spoil(w)
			sh := w.ship()
			sh.Rollouts = []string{good, bad}
			w.wantBound(bad, sh, good, mineID) // the newest entry that passes

			sh.Thread = otherID
			w.wantNone(bad, sh)
		})
	}
}

func TestCodexMatchesTheShipsDirectoryThroughSymlinks(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(w.work, link); err != nil {
		t.Fatal(err)
	}
	for id, m := range map[string]struct{ recorded, ship string }{
		mineID:  {recorded: w.work, ship: link + "/"},
		otherID: {recorded: link, ship: w.work},
	} {
		p := w.rollout(day, id, meta{cwd: m.recorded})
		sh := w.ship()
		sh.Thread, sh.Dir = id, m.ship
		w.wantBound(p, sh, p, id)
	}
}

func TestCodexSearchBindsTheOneThreadStartedSinceTheLaunch(t *testing.T) {
	t.Parallel()
	w := newCodexWorld(t)
	sh := w.ship()
	mine := w.rollout(day, mineID, meta{at: launch.Add(500 * time.Millisecond)})
	w.rollout(day, "01a1cc45-4c41-7913-b762-947f749d8831", meta{parent: mineID})
	w.rollout(day, "01a1cc45-4c41-7913-b762-947f749d8832", meta{forked: mineID})
	w.rollout(day, "01a1cc45-4c41-7913-b762-947f749d8833", meta{cwd: "/work/elsewhere"})
	w.rollout(day, "01a1cc45-4c41-7913-b762-947f749d8834", meta{at: launch.Add(-time.Minute)})
	w.wantBound("", sh, mine, mineID)

	w.rollout(day, otherID, meta{})
	w.wantNone("", sh)
}

func TestCodexSearchStartsOneLocalDayBeforeTheLaunch(t *testing.T) {
	t.Parallel()
	west := time.FixedZone("west", -8*60*60)
	for name, c := range map[string]struct {
		launched time.Time
		zone     *time.Location
		day      string
		found    bool
	}{
		"a thread after midnight":        {time.Date(2026, 11, 11, 23, 59, 59, 0, time.UTC), time.UTC, "2026/11/12", true},
		"the day before the local date":  {time.Date(2026, 11, 12, 3, 0, 0, 0, time.UTC), west, "2026/11/10", true},
		"two days before the local date": {time.Date(2026, 11, 12, 3, 0, 0, 0, time.UTC), west, "2026/11/09", false},
		"in an earlier year":             {time.Date(2026, 1, 1, 0, 30, 0, 0, time.UTC), time.UTC, "2025/12/31", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCodexWorld(t)
			sh := w.ship()
			sh.Launched, sh.Zone = c.launched, c.zone
			p := w.rollout(c.day, mineID, meta{at: c.launched.Add(2 * time.Second)})
			if c.found {
				w.wantBound("", sh, p, mineID)
				return
			}
			control := w.rollout("2026/11/11", otherID, meta{at: c.launched.Add(2 * time.Second)})
			w.wantBound("", sh, control, otherID) // the folder that is too early doesn't make a second match
		})
	}
}
