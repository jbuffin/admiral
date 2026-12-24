package ships

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/pathid"
)

// gitWorktree is one entry of git worktree list; branch is a full ref, "" when detached or bare.
type gitWorktree struct{ path, branch string }

type worktreesEntry struct {
	list []gitWorktree
	real []string // each list path with its symlinks followed, resolved once per read
	at   time.Time
}

// Short, because a ship often makes its worktree after it is first listed.
const worktreesLifetime = 30 * time.Second

// worktreesOf is the worktrees of dir's repository, the main one first, cached for worktreesLifetime.
func (s *Service) worktreesOf(dir string) worktreesEntry {
	now := s.worktreesNow
	if now == nil {
		now = time.Now
	}
	s.worktreesMu.Lock()
	e, ok := s.worktrees[dir]
	s.worktreesMu.Unlock()
	if ok && now().Sub(e.at) < worktreesLifetime {
		return e
	}
	read := s.worktreeList
	if read == nil {
		read = readWorktrees
	}
	e = worktreesEntry{list: read(dir)}
	for _, w := range e.list {
		e.real = append(e.real, resolved(w.path))
	}
	e.at = now()
	s.worktreesMu.Lock()
	if s.worktrees == nil {
		s.worktrees = map[string]worktreesEntry{}
	}
	s.worktrees[dir] = e
	s.worktreesMu.Unlock()
	return e
}

func readWorktrees(dir string) []gitWorktree {
	out, err := launcher.BoundedGit(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil
	}
	return parseWorktrees(out)
}

// parseWorktrees reads the -z form, since a path may hold a newline; a prunable entry names no real worktree and is dropped.
func parseWorktrees(out string) []gitWorktree {
	var list []gitWorktree
	for _, line := range strings.Split(out, "\x00") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			list = append(list, gitWorktree{path: path})
		} else if branch, ok := strings.CutPrefix(line, "branch "); ok && len(list) > 0 {
			list[len(list)-1].branch = branch
		} else if name, _, _ := strings.Cut(line, " "); name == "prunable" && len(list) > 0 {
			list = list[:len(list)-1] // git writes it last in its entry
		}
	}
	return list
}

// ownHead is the head branch of the first open PR the ship does not only review and whose head is known.
func ownHead(open []string, prs []moor.PR, head func(url string) string) string {
	for _, u := range open {
		if slices.ContainsFunc(prs, func(pr moor.PR) bool { return pr.URL == u && pr.Reviewing }) {
			continue
		}
		if h := head(u); h != "" {
			return h
		}
	}
	return ""
}

// openDir is the folder to open for a ship with no Admiral worktree: the linked worktree of dir a pane is in, else the
// one on the head branch, else dir. Neither the main worktree nor dir itself counts, and only git's own paths are returned.
func (s *Service) openDir(dir string, panes []string, head string) string {
	if dir == "" {
		return ""
	}
	e := s.worktreesOf(dir)
	list, real := e.list, e.real
	if len(list) < 2 {
		return dir
	}
	own := resolved(dir)
	counts := func(i int) bool {
		if i == 0 || real[i] == "" {
			return false
		}
		same, err := pathid.Same(real[i], own)
		return err != nil || !same
	}
	for _, pane := range panes {
		p, deepest := resolved(pane), -1
		for i, root := range real {
			if inside(root, p) && (deepest < 0 || len(root) > len(real[deepest])) {
				deepest = i
			}
		}
		if deepest >= 0 && counts(deepest) {
			return list[deepest].path
		}
	}
	if head != "" {
		for i, w := range list {
			if w.branch == "refs/heads/"+head && counts(i) {
				return w.path
			}
		}
	}
	return dir
}

// resolved is path's real spelling, "" when it does not exist.
func resolved(path string) string {
	if path == "" {
		return ""
	}
	r, err := pathid.Resolve(path)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(r); err != nil {
		return ""
	}
	return r
}

func inside(root, path string) bool {
	in, err := pathid.Inside(path, root)
	return err == nil && in
}
