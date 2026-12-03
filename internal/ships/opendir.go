package ships

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
)

// gitWorktree is one entry of git worktree list; branch is a full ref, "" when detached or bare.
type gitWorktree struct{ path, branch string }

type worktreesEntry struct {
	list []gitWorktree
	at   time.Time
}

// Short, because a ship often makes its worktree after it is first listed.
const worktreesLifetime = 30 * time.Second

// worktreesOf is the worktrees of dir's repository, the main one first, cached for worktreesLifetime.
func (s *Service) worktreesOf(dir string) []gitWorktree {
	s.worktreesMu.Lock()
	e, ok := s.worktrees[dir]
	s.worktreesMu.Unlock()
	if ok && time.Since(e.at) < worktreesLifetime {
		return e.list
	}
	read := s.worktreeList
	if read == nil {
		read = readWorktrees
	}
	list := read(dir)
	s.worktreesMu.Lock()
	if s.worktrees == nil {
		s.worktrees = map[string]worktreesEntry{}
	}
	s.worktrees[dir] = worktreesEntry{list: list, at: time.Now()}
	s.worktreesMu.Unlock()
	return list
}

func readWorktrees(dir string) []gitWorktree {
	out, err := launcher.BoundedGit(dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	var list []gitWorktree
	for _, line := range strings.Split(out, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			list = append(list, gitWorktree{path: path})
		} else if branch, ok := strings.CutPrefix(line, "branch "); ok && len(list) > 0 {
			list[len(list)-1].branch = branch
		}
	}
	return list
}

// openDir is the folder to open for a ship with no Admiral worktree: the linked worktree of dir a pane is in, else the
// one on the head branch, else dir. Neither the main worktree nor dir itself counts, and only git's own paths are returned.
func (s *Service) openDir(dir string, panes []string, head string) string {
	if dir == "" {
		return ""
	}
	list := s.worktreesOf(dir)
	if len(list) < 2 {
		return dir
	}
	own := resolved(dir)
	real := make([]string, len(list))
	for i, w := range list {
		real[i] = resolved(w.path)
	}
	counts := func(i int) bool { return i > 0 && real[i] != "" && real[i] != own }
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

// resolved is path with its symlinks followed, "" when it does not exist.
func resolved(path string) string {
	if path == "" {
		return ""
	}
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	return r
}

func inside(root, path string) bool {
	return root != "" && (path == root || strings.HasPrefix(path, root+string(filepath.Separator)))
}
