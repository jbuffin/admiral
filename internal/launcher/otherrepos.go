package launcher

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/repofinder"
)

// A ship learns where its fleet keeps checkouts from these names; Admiral owns both.
const (
	SearchRootsEnv = "ADMIRAL_SEARCH_ROOTS"
	CloneRootEnv   = "ADMIRAL_CLONE_ROOT"
)

// fleetRepoRoots are a fleet's roots as a ship's env holds them: the search roots and the clone root, and the clone root alone.
func fleetRepoRoots(fleet config.Fleet) (roots, clone string) {
	home, _ := os.UserHomeDir()
	return strings.Join(repofinder.FleetRoots(fleet.SearchRoots, fleet.CloneRoot), string(os.PathListSeparator)),
		repofinder.CloneRoot(fleet.CloneRoot, fleet.SearchRoots, home)
}

// A launch with no text of its own starts the harness with none, so it gets no section.
func withOtherRepositories(req Request, prompt, worktree, session string, localOnly bool) string {
	if req.Prompt != "" || req.Bare || prompt == "" {
		return prompt
	}
	dir := filepath.Dir(worktree)
	section := "## Other repositories\n\n" +
		"You work in a worktree Admiral made at " + worktree + ". The directory beside it, " + dir + ", is Admiral's: do not look there for other repositories or put them there. " +
		"When the work needs another repository, first look for a checkout of it in the directories $ADMIRAL_SEARCH_ROOTS lists (up to two levels down; its origin remote names the repository). " +
		"If one is there, fetch it, then run `git worktree add -b admiral/" + session + " '" + filepath.Join(dir, session) + "-<repo>' origin/<default branch>` from it and work in that worktree. " +
		"If that branch or path already exists and you made it earlier in this voyage, work in it; do not make it again. " +
		"If you did not make it, it belongs to another ship: never reuse, reset or delete it; stop and say so. " +
		"Never switch branches or commit in that checkout itself. " +
		"Clone into $ADMIRAL_CLONE_ROOT only when no checkout exists, then work in a worktree of that clone the same way."
	// pull/N/head is a GitHub ref.
	if !localOnly {
		section += "\n\n" + prGuidance
	}
	return prompt + "\n\n" + section
}
