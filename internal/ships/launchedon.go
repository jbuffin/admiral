package ships

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

const launchedOnWhy = "the ship was launched or ordered on it or its stack"

// urlAndPR is a launch URL and, when it is a page under a PR, the PR's own URL.
func urlAndPR(url string) []string {
	return append([]string{url}, conversation.PRURLsInText(url)...)
}

// recordLaunch keeps what the server itself launched the ship on, which no tmux option can take back.
// mark is from before the launch: the poll may add to the new ship's record while it is in flight.
func (s *Service) recordLaunch(session string, req launcher.Request, mark uint64) {
	var err error
	if req.Session != "" {
		// A wake's or hand's text names the ship's own PRs, so only its URL counts.
		err = s.State.AddLaunchedOn(session, urlAndPR(req.URL)...)
	} else {
		text := strings.Join([]string{req.Note, req.Text, req.EventText, req.Template}, "\n")
		err = s.State.ResetLaunchedOnSince(session, append(urlAndPR(req.URL), conversation.PRURLsInText(text)...), mark)
	}
	s.logUnrecorded(session, err)
}

// recordOrder adds the order check's targets; they come from tmux, which can only widen a record that never shrinks.
func (s *Service) recordOrder(session, url string, targets []string) {
	if _, _, _, _, ok := moor.ParseStack(url); ok {
		targets = append(slices.Clone(targets), url)
	}
	s.logUnrecorded(session, s.State.AddLaunchedOn(session, targets...))
}

func (s *Service) logUnrecorded(session string, err error) {
	if err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: what it was launched on cannot be written: %v\n", session, err)
	}
}

// urlKey makes every spelling GitHub answers alike compare equal, since the ship writes its own PR list.
func urlKey(url string) string {
	if host, repo, number, ok := moor.ParsePR(url); ok {
		if n, err := strconv.Atoi(number); err == nil {
			url = "https://" + host + "/" + repo + "/pull/" + strconv.Itoa(n)
		}
	}
	return strings.ToLower(url)
}

func namesPROrStack(url string) bool {
	_, _, _, pr := moor.ParsePR(url)
	_, _, _, _, stack := moor.ParseStack(urlKey(url))
	return pr || stack
}

func (s *Service) launchedKeys(session string) map[string]bool {
	out := map[string]bool{}
	for _, u := range s.State.LaunchedOn(session) {
		out[urlKey(u)] = true
	}
	return out
}

// notLaunchedOn drops the recorded PRs by URL alone, without asking GitHub about stacks.
func (s *Service) notLaunchedOn(session string, prs []string) []string {
	keys := s.launchedKeys(session)
	return slices.DeleteFunc(slices.Clone(prs), func(u string) bool { return keys[urlKey(u)] })
}

// launchedOn says auto-merge must leave url: it, its stack or a layer of that stack is on the record.
func (s *Service) launchedOn(ctx context.Context, gh moor.GitHub, session, url string) (bool, error) {
	keys := s.launchedKeys(session)
	if keys[urlKey(url)] {
		return true, nil
	}
	// An issue URL can name no stack, so a ship launched on one needs no read.
	if !slices.ContainsFunc(s.State.LaunchedOn(session), namesPROrStack) {
		return false, nil
	}
	d, err := gh.PullRequestDetail(ctx, url)
	if err != nil || d.Stack == nil {
		return false, err
	}
	// A stack merges whole, so one recorded layer keeps all of it.
	return keys[urlKey(d.Stack.URL)] || slices.ContainsFunc(d.Stack.Entries, func(e moor.DetailStackEntry) bool { return keys[urlKey(e.URL)] }), nil
}
