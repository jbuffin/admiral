package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var itemStateURL = regexp.MustCompile(`^https://([^/\s]+)/([^/\s]+)/([^/\s]+)/(?:pull|issues)/([0-9]+)$`)

// ItemStates maps each pull request or issue URL on the client's host to OPEN, MERGED or CLOSED, in one aliased query.
// A URL GitHub does not answer for is left out, whatever error it gave, so one hidden repository hides no other answer.
func (c *Client) ItemStates(ctx context.Context, urls []string) (map[string]string, error) {
	var q strings.Builder
	q.WriteString("query {")
	aliases := map[string]string{}
	for i, u := range urls {
		m := itemStateURL.FindStringSubmatch(u)
		if m == nil || !strings.EqualFold(m[1], c.host) || !ValidSegment(m[2]) || !ValidSegment(m[3]) {
			continue
		}
		// GraphQL refuses the whole query over one number that is not an Int.
		n, err := strconv.ParseInt(m[4], 10, 32)
		if err != nil {
			continue
		}
		alias := fmt.Sprintf("u%d", i)
		aliases[alias] = u
		fmt.Fprintf(&q, " %s: repository(owner: %q, name: %q) { issueOrPullRequest(number: %d) { __typename ... on Issue { state } ... on PullRequest { state } } }", alias, m[2], m[3], n)
	}
	q.WriteString(" }")
	out := map[string]string{}
	if len(aliases) == 0 {
		return out, nil
	}
	token, err := c.Token(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, c.callFailed(errTimeout)
	}
	if err != nil {
		return nil, err
	}
	stdout, stderr, err := c.gh(ctx, []string{"api", "graphql", "--hostname", c.host, "-f", "query=" + q.String()}, c.tokenVar(), token)
	if err != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, c.callFailed(errTimeout)
		}
		return nil, ctx.Err()
	}
	var body struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []struct {
			Path []any `json:"path"`
		} `json:"errors"`
	}
	understood := json.Unmarshal([]byte(stdout), &body) == nil && body.Data != nil
	for alias, u := range aliases {
		var r *struct{ IssueOrPullRequest *struct{ State string } }
		if json.Unmarshal(body.Data[alias], &r) == nil && r != nil && r.IssueOrPullRequest != nil && r.IssueOrPullRequest.State != "" {
			out[u] = r.IssueOrPullRequest.State
		}
	}
	// An error with no path is about the call, not one of its items.
	failed := !understood
	for _, e := range body.Errors {
		failed = failed || len(out) == 0 && len(e.Path) == 0
	}
	if !failed {
		return out, nil
	}
	if errors.Is(err, errTimeout) || errors.Is(err, exec.ErrNotFound) {
		return nil, c.callFailed(err)
	}
	msg := strings.TrimPrefix(redact(strings.TrimSpace(stderr), token), "gh: ")
	if msg == "" {
		msg = "GitHub's answer was not understood"
	}
	return nil, fmt.Errorf("pull request and issue lookup failed: %s", msg)
}
