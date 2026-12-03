package ships

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAWorktreePathWithANewlineAddsNoEntryAndAPrunableOneIsSkipped(t *testing.T) {
	forged := "/src/a\nworktree /etc\nbranch refs/heads/etc"
	out := strings.Join([]string{
		"worktree /src", "HEAD 1111", "branch refs/heads/main", "",
		"worktree " + forged, "HEAD 2222", "branch refs/heads/a", "",
		"worktree /gone", "HEAD 3333", "branch refs/heads/gone", "prunable gitdir file points to non-existent location", "",
	}, "\x00") + "\x00"

	want := []gitWorktree{{path: "/src", branch: "refs/heads/main"}, {path: forged, branch: "refs/heads/a"}}
	if got := parseWorktrees(out); !slices.Equal(got, want) {
		t.Errorf("worktrees = %q, want %q", got, want)
	}
}

func TestTheWorktreeListIsReadOncePerDirectoryUntilItsLifetimeEnds(t *testing.T) {
	f := mooredService(t, nil)
	f.s.originSlug = (&originReader{}).read
	r := &originReader{}
	f.s.worktreeList = func(dir string) []gitWorktree { r.read(dir); return nil }
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f.s.worktreesNow = func() time.Time { return now }

	f.s.ship(liveSession("hood", "/src/widgets"))
	now = now.Add(worktreesLifetime - time.Second)
	f.s.ship(liveSession("nelson", "/src/widgets"))
	if n := r.count("/src/widgets"); n != 1 {
		t.Errorf("worktrees read %d times within the lifetime, want 1", n)
	}

	now = now.Add(time.Second)
	f.s.ship(liveSession("hood", "/src/widgets"))
	if n := r.count("/src/widgets"); n != 2 {
		t.Errorf("worktrees read %d times after the lifetime, want 2", n)
	}
}
