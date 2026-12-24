// Package transcriptfs opens a harness's transcript file. The path comes from a pane option anything in the pane can write, so only a regular file with no symlink on the way is read: under <config dir>/projects/ for Claude Code, <config dir>/session-state/<id>/events.jsonl for Copilot, and <Codex home>/sessions/ for Codex.
package transcriptfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// ErrRefused is a path Admiral will not read; one that is merely missing is a not-exist error.
var ErrRefused = errors.New("not a regular transcript file under the harness's config directory")

// rootDir is the directory below the config dir that holds a harness's transcripts (the config dir is Codex's home for Codex); the layout follows the harness, not the path's shape.
func rootDir(harness string) string {
	switch harness {
	case "copilot":
		return "session-state"
	case "codex":
		return "sessions"
	}
	return "projects"
}

// Resolve returns the real projects/ and the path below it. The config dir and projects/ may be links (a dotfiles ~/.claude); nothing below them may.
func Resolve(configDir, p string) (root, rel string, err error) {
	return ResolveFor("claude", configDir, p)
}

// ResolveFor is Resolve for a harness's layout.
func ResolveFor(harness, configDir, p string) (root, rel string, err error) {
	if !sessionhost.ValidTranscriptPath(p) {
		return "", "", ErrRefused
	}
	p = filepath.Clean(p)
	root, err = existing(filepath.Join(configDir, rootDir(harness)))
	if err != nil {
		return "", "", err
	}
	parts := []string{filepath.Base(p)}
	for cur := filepath.Dir(p); ; cur = filepath.Dir(cur) {
		if same, err := pathid.Same(cur, root); err == nil && same {
			break
		}
		if filepath.Dir(cur) == cur {
			return "", "", ErrRefused
		}
		parts = append([]string{filepath.Base(cur)}, parts...)
	}
	if harness == "copilot" && !(len(parts) == 2 && sessionFile.MatchString(parts[0]) && parts[1] == "events.jsonl") {
		return "", "", ErrRefused
	}
	at := root
	for i, part := range parts {
		at = filepath.Join(at, part)
		fi, err := os.Lstat(at)
		switch {
		case err != nil:
			return "", "", err
		case fi.Mode()&os.ModeSymlink != 0:
			return "", "", ErrRefused
		case i < len(parts)-1 && !fi.IsDir():
			return "", "", ErrRefused
		case i == len(parts)-1 && !fi.Mode().IsRegular():
			return "", "", ErrRefused
		}
	}
	return root, filepath.Join(parts...), nil
}

// Open goes through os.Root, so a link swapped in after the checks can only lead to another file under the root; O_NONBLOCK keeps a swapped-in FIFO from blocking.
func Open(configDir, p string) (*os.File, os.FileInfo, error) {
	return OpenFor("claude", configDir, p)
}

// OpenFor is Open for a harness's layout.
func OpenFor(harness, configDir, p string) (*os.File, os.FileInfo, error) {
	root, rel, err := ResolveFor(harness, configDir, p)
	if err != nil {
		return nil, nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	f, err := r.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrRefused, err)
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, ErrRefused
	}
	return f, info, nil
}

var sessionFile = regexp.MustCompile(`^` + uuidForm + `$`)

// IsSessionID reports whether s is a UUID of any version: Codex's thread ids are version 7.
func IsSessionID(s string) bool { return sessionFile.MatchString(s) }

func SessionID(p string) (string, bool) {
	return SessionIDFor("claude", p)
}

// SessionIDFor is the session id a harness's transcript path names: Copilot's is its directory.
func SessionIDFor(harness, p string) (string, bool) {
	if harness == "copilot" {
		id := filepath.Base(filepath.Dir(p))
		return id, filepath.Base(p) == "events.jsonl" && sessionFile.MatchString(id)
	}
	if harness == "codex" {
		if id, ok := CodexThreadID(p); ok {
			return id, true
		}
	}
	name := filepath.Base(p)
	id := name[:max(0, len(name)-len(".jsonl"))]
	return id, harness != "codex" && filepath.Ext(name) == ".jsonl" && sessionFile.MatchString(id)
}

const uuidForm = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

// A thread/revert rollout names the thread first and its own rollout id after "_".
var codexRollout = regexp.MustCompile(`^rollout-.+-(` + uuidForm + `)(?:_` + uuidForm + `)?\.jsonl$`)

// CodexThreadID is the thread a Codex rollout path names, under either path flavor.
func CodexThreadID(p string) (string, bool) {
	m := codexRollout.FindStringSubmatch(p[strings.LastIndexAny(p, `/\`)+1:])
	if m == nil {
		return "", false
	}
	return m[1], true
}

// existing is the real spelling of p, which must exist.
func existing(p string) (string, error) {
	real, err := pathid.Resolve(p)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(real); err != nil {
		return "", err
	}
	return real, nil
}

// Find searches the directories in projects/ for a session stored under a name other than the computed one. ErrRefused means the entry holding the file was refused.
func Find(configDir, id string) (string, error) {
	if !sessionFile.MatchString(id) {
		return "", ErrRefused
	}
	root, err := existing(filepath.Join(configDir, "projects"))
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	var refused bool
	for _, e := range entries {
		if !e.IsDir() { // DirEntry does not follow links, so a symlinked directory is skipped too
			continue
		}
		p := filepath.Join(root, e.Name(), id+".jsonl")
		if _, _, err := Resolve(configDir, p); err == nil {
			return p, nil
		} else if errors.Is(err, ErrRefused) {
			refused = true
		}
	}
	if refused {
		return "", ErrRefused
	}
	return "", os.ErrNotExist
}
