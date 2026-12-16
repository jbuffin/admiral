package transcriptfs

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// CodexShip is what Admiral knows of a Codex ship when it binds a rollout to it.
type CodexShip struct {
	Thread   string // the ship's Codex thread, "" when none was recorded
	Dir      string // the ship's directory; "" binds nothing
	Legacy   bool   // a record made before the directory was kept, so there is none to check
	Shared   bool   // another Codex runs in the directory, so no search can tell their rollouts apart
	Launched time.Time
	Rollouts []string       // the ship's rollouts list, oldest first
	Zone     *time.Location // whose dates name the rollout folders; nil means local
}

// A session_meta line carries the base instructions, so it is long but not unbounded.
const sessionMetaCap = 1 << 20

type sessionMeta struct {
	ID        string    `json:"id"`
	Cwd       string    `json:"cwd"`
	Parent    string    `json:"parent_thread_id"`
	Forked    string    `json:"forked_from_id"`
	Timestamp time.Time `json:"timestamp"`
}

// HookPath is the path of a pane's transcript option, "<unix ns> <source> <path>", or "".
func HookPath(raw string) string {
	parts := strings.SplitN(raw, " ", 3)
	if len(parts) != 3 || !sessionhost.ValidTranscriptPath(parts[2]) {
		return ""
	}
	return parts[2]
}

// BindCodex is the rollout under codexHome that is this ship's conversation, and its thread id.
// The hook path, the rollouts list and the files are a pane's to write: with a recorded thread only the hook path of that thread binds.
func BindCodex(codexHome, hookPath string, sh CodexShip) (path, id string, ok bool) {
	if codexHome == "" {
		return "", "", false
	}
	if sh.Thread != "" {
		if id, _, ok := sh.own(codexHome, hookPath); ok && id == sh.Thread {
			return hookPath, id, true
		}
		return "", "", false
	}
	for _, p := range slices.Backward(sh.Rollouts) {
		if id, _, ok := sh.own(codexHome, p); ok {
			return p, id, true
		}
	}
	return sh.search(codexHome)
}

// OwnsCodexRollout reports whether p is a rollout under codexHome of a thread run in the ship's directory.
func OwnsCodexRollout(codexHome, p string, sh CodexShip) bool {
	_, _, ok := sh.own(codexHome, p)
	return ok
}

// own is the thread of the rollout at p, when its first line agrees with its name and the ship's directory.
func (sh CodexShip) own(codexHome, p string) (string, sessionMeta, bool) {
	id, named := CodexThreadID(p)
	if !named {
		return "", sessionMeta{}, false
	}
	f, _, err := OpenFor("codex", codexHome, p)
	if err != nil {
		return "", sessionMeta{}, false
	}
	defer f.Close()
	line, err := bufio.NewReader(io.LimitReader(f, sessionMetaCap)).ReadBytes('\n')
	if err != nil {
		return "", sessionMeta{}, false
	}
	var first struct {
		Type    string      `json:"type"`
		Payload sessionMeta `json:"payload"`
	}
	if json.Unmarshal(line, &first) != nil || first.Type != "session_meta" || first.Payload.ID != id {
		return "", sessionMeta{}, false
	}
	if sh.Dir == "" {
		return id, first.Payload, sh.Legacy
	}
	return id, first.Payload, SameDir(sh.Dir, first.Payload.Cwd)
}

// SameDir reports whether a and b name one directory, through links.
func SameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// search is the one top-level thread started in the ship's directory since its launch; two are no answer.
func (sh CodexShip) search(codexHome string) (path, id string, ok bool) {
	if sh.Dir == "" || sh.Shared || sh.Launched.IsZero() {
		return "", "", false
	}
	zone := sh.Zone
	if zone == nil {
		zone = time.Local
	}
	// The day before covers a launch near midnight and a zone that changed since.
	from := sh.Launched.In(zone).AddDate(0, 0, -1).Format("2006/01/02")
	for _, day := range dayDirs(codexHome, from) {
		entries, _ := os.ReadDir(day)
		for _, e := range entries {
			p := filepath.Join(day, e.Name())
			found, meta, own := sh.own(codexHome, p)
			if !own || meta.Parent != "" || meta.Forked != "" || meta.Timestamp.Before(sh.Launched) {
				continue
			}
			if ok {
				return "", "", false
			}
			path, id, ok = p, found, true
		}
	}
	return path, id, ok
}

// dayDirs is the YYYY/MM/DD rollout folders dated from on, oldest first; "" is every one.
func dayDirs(codexHome, from string) []string {
	sessions := filepath.Join(codexHome, rootDir("codex"))
	days := []string{sessions}
	for range 3 { // year, month, day
		var next []string
		for _, d := range days {
			entries, _ := os.ReadDir(d)
			for _, e := range entries {
				p := filepath.Join(d, e.Name())
				rel, err := filepath.Rel(sessions, p)
				rel = filepath.ToSlash(rel)
				if err == nil && e.IsDir() && rel >= from[:min(len(rel), len(from))] {
					next = append(next, p)
				}
			}
		}
		days = next
	}
	return days
}

// FindCodexRollout is the thread's rollout under codexHome, the latest when there are several. Only names are read.
func FindCodexRollout(codexHome, thread string) (path string, ok bool) {
	if codexHome == "" || !IsSessionID(thread) {
		return "", false
	}
	for _, day := range dayDirs(codexHome, "") {
		entries, _ := os.ReadDir(day)
		for _, e := range entries {
			p := filepath.Join(day, e.Name())
			if id, named := CodexThreadID(p); !named || id != thread {
				continue
			}
			if _, _, err := ResolveFor("codex", codexHome, p); err == nil {
				path, ok = p, true
			}
		}
	}
	return path, ok
}
