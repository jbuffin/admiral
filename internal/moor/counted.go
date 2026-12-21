package moor

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/delay"
)

var defaultRetryWindow = delay.From("ADMIRAL_MOOR_RETRY", 8*time.Second)

// GitHub is the fleet's built-in GitHub client.
type GitHub interface {
	Host() string
	// OpenPRs maps each URL GitHub knows to whether it is open; a URL left out
	// is one GitHub could not confirm. heads maps a URL to its head branch.
	OpenPRs(ctx context.Context, urls []string) (open map[string]bool, heads map[string]string, err error)
	// PullRequests asks for every URL in one call. A URL GitHub answers NOT_FOUND
	// for is left out; an error is a failed call, not an answer, except an *Unanswered
	// beside a good answer for the PRs not named in it.
	PullRequests(ctx context.Context, urls []string) (map[string]Status, error)
	// PullRequestDetail reads one pull request in full, fresh, with one query.
	PullRequestDetail(ctx context.Context, url string) (Detail, error)
	// DefaultMergeMethod is the repository's default merge method (merge, squash or rebase) and the methods it allows, in that order.
	DefaultMergeMethod(ctx context.Context, nameWithOwner string) (string, []string, error)
	// MergePR merges one pull request with the method, only while its head is still head. Only the engineer's Merge act and
	// auto-merge call it. An error is gh's message; ErrMergeTimeout says gh ran past its limit, so the merge may have happened.
	MergePR(ctx context.Context, url, method, head string) error
	// StackOpenPRs is the open layers of GitHub's stack number in owner/repo, bottom first, as PR URLs on this client's host;
	// found is false when GitHub answers 404 for the stack, and an error is any other failed call.
	StackOpenPRs(ctx context.Context, owner, repo string, number int) (urls []string, found bool, err error)
	// MergeStack merges GitHub's stack number stackNumber in repo (OWNER/NAME) with the method, from no checkout. Its errors are MergePR's.
	MergeStack(ctx context.Context, repo string, stackNumber int, method string) error
	// LinkStack makes the PRs numbers (bottom to top, in repo OWNER/NAME) one stack on GitHub with gh stack link, from no checkout,
	// on base, the bottom PR's base branch. Its errors are MergePR's.
	LinkStack(ctx context.Context, repo, base string, numbers []int) error
	// UpdateBranch merges the base into the PR's head with gh pr update-branch. Only the engineer's Update branch act calls it. Its errors are MergePR's.
	UpdateBranch(ctx context.Context, url string) error
	// MarkReadyForReview takes the draft PR at url out of draft with gh pr ready. Only the engineer's Mark ready for review act calls it. Its errors are MergePR's.
	MarkReadyForReview(ctx context.Context, url string) error
	// ReRequestReview asks GitHub to request another review from login, a GitHub reviewer of the pull request at prURL.
	// An error is GitHub's own refusal, a failed lookup of the ids, a reviewer that is not a User or a Bot, no review of login in
	// the window the lookup reads, or says the call did not finish in time.
	ReRequestReview(ctx context.Context, prURL, login string) error
}

// ErrMergeTimeout is a merge whose result is unknown.
var ErrMergeTimeout = errors.New("the merge did not finish in time, so its result is unknown")

// Check is what counting a ship's PRs needs.
type Check struct {
	Fleet  string
	GitHub GitHub // nil when the fleet has no GitHub source
	Route  func(host, nameWithOwner string) string
	// RetryWindow bounds how long a failing GitHub is retried before the ship sails off; zero is ADMIRAL_MOOR_RETRY, or 8 seconds.
	RetryWindow time.Duration
}

// Counted returns the PRs that count towards mooring: GitHub confirms them open,
// they are on the client's host and they route to the ship's fleet.
func Counted(ctx context.Context, c Check, prs []string) []string {
	out, _, _ := CountedAnswered(ctx, c, prs)
	return out
}

// CountedAnswered is Counted that also gives the head branches and says whether GitHub answered: false is a failed
// check, not "none open".
func CountedAnswered(ctx context.Context, c Check, prs []string) (counted []string, heads map[string]string, answered bool) {
	if c.GitHub == nil || c.Route == nil {
		return nil, nil, true
	}
	var candidates []string
	for _, u := range prs {
		m := prURL.FindStringSubmatch(u)
		if m == nil || !strings.EqualFold(m[1], c.GitHub.Host()) || c.Route(m[1], m[2]+"/"+m[3]) != c.Fleet {
			continue
		}
		candidates = append(candidates, u)
	}
	if len(candidates) == 0 {
		return nil, nil, true
	}
	window := c.RetryWindow
	if window == 0 {
		window = defaultRetryWindow
	}
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	pause := min(window/5, 500*time.Millisecond)
	for {
		open, heads, err := c.GitHub.OpenPRs(ctx, candidates)
		if err == nil {
			var out []string
			for _, u := range candidates {
				if open[u] {
					out = append(out, u)
				}
			}
			return out, heads, true
		}
		select {
		case <-ctx.Done():
			return nil, nil, false
		case <-time.After(pause):
		}
	}
}
