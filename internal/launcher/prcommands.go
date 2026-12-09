package launcher

import (
	"strconv"
	"strings"
)

// The launch text and the real-git test share these, so the commands a ship is told cannot drift from the ones that work.
const (
	prFetchCommand  = "git fetch origin pull/N/head"
	prDetachCommand = "git switch --detach FETCH_HEAD"
	prPushCommand   = "git push origin HEAD:<branch>"
)

// prCommand fills a guidance command's N and <branch>.
func prCommand(command string, number int, branch string) string {
	return strings.NewReplacer("pull/N/", "pull/"+strconv.Itoa(number)+"/", "<branch>", branch).Replace(command)
}

const prGuidance = "To read or review an existing pull request, number N, fetch it without checking out its branch: `" +
	prFetchCommand + " && " + prDetachCommand + "`. " +
	"Git refuses `gh pr checkout` when another worktree, another ship's or the engineer's checkout, already has that branch. " +
	"To push a change to a pull request whose branch is in origin, commit on the detached HEAD and push with `" + prPushCommand + "`."
