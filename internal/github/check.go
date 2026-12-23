package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// The most of each one change check query holds, to stay inside the client's call limit: a search takes far longer.
const (
	checkLookups  = 100
	checkSearches = 10
)

// Change is a change check's answer for one baseline.
type Change struct {
	Changed bool
	Err     error // part of this baseline's check failed, so a false Changed says nothing
}

type checkAlias struct {
	of     int // the baseline it answers for
	search bool
	vars   []string
	text   func(vars []string) string
	verify func(data json.RawMessage) bool // whether it matches the baseline; data is nil for an issue GitHub hides
}

// CheckChanges asks, in as few queries as it can, whether what each baseline saw still holds.
// Its error is a rate limit, which leaves every baseline unanswered.
func (c *Client) CheckChanges(ctx context.Context, token string, bases []*Baseline) ([]Change, error) {
	var lookups, searches []checkAlias
	for i, b := range bases {
		for _, a := range checkAliases(i, b) {
			if a.search {
				searches = append(searches, a)
			} else {
				lookups = append(lookups, a)
			}
		}
	}
	out := make([]Change, len(bases))
	for len(lookups)+len(searches) > 0 {
		n, m := min(checkLookups, len(lookups)), min(checkSearches, len(searches))
		batch := append(lookups[:n:n], searches[:m]...)
		lookups, searches = lookups[n:], searches[m:]
		if err := c.checkQuery(ctx, token, batch, out); err != nil {
			if GraphQLRateLimited(err) {
				return nil, err
			}
			for _, a := range batch {
				out[a.of].Err = err
			}
		}
	}
	return out, nil
}

func checkAliases(of int, b *Baseline) []checkAlias {
	var out []checkAlias
	issue := func(repo string, number int, fields string, verify func(*gqlNode) bool) {
		owner, name, _ := strings.Cut(repo, "/")
		out = append(out, checkAlias{of: of, vars: []string{owner, name},
			text: func(v []string) string {
				return fmt.Sprintf("repository(owner: %s, name: %s) { issueOrPullRequest(number: %d) { %s } }", v[0], v[1], number, fields)
			},
			verify: func(data json.RawMessage) bool {
				var d struct {
					Issue *gqlNode `json:"issueOrPullRequest"`
				}
				if json.Unmarshal(data, &d) != nil || d.Issue == nil {
					return verify(&gqlNode{})
				}
				return verify(d.Issue)
			}})
	}
	for _, have := range b.Issues {
		fields := "updatedAt state "
		if have.Parent != nil {
			fields += "subIssues(first: 100) { totalCount nodes { url } " + pageInfo + " }"
		} else {
			fields += "subIssues(first: 1) { totalCount }"
		}
		if have.State != "CLOSED" {
			fields += " blockedBy(first: 50) { nodes { url state } " + pageInfo + " }"
		}
		issue(have.Repo, have.Number, "... on Issue { "+fields+" }", func(g *gqlNode) bool {
			if g.UpdatedAt != have.UpdatedAt || g.State != have.State || g.SubIssues.TotalCount != have.Subs {
				return false
			}
			if have.State != "CLOSED" {
				var blockers []string
				for _, bl := range g.BlockedBy.Nodes {
					blockers = append(blockers, blockerFact(bl.URL, bl.State))
				}
				// A list the check can't see whole counts as changed.
				if g.BlockedBy.PageInfo.HasNextPage || !slices.Equal(blockers, have.Blockers) {
					return false
				}
			}
			if have.Parent == nil {
				return true
			}
			var children []string
			for _, s := range g.SubIssues.Nodes {
				children = append(children, s.URL)
			}
			return !g.SubIssues.PageInfo.HasNextPage && slices.Equal(children, have.Parent.Children)
		})
		if have.Parent != nil {
			out = append(out, hitsAliases(of, have)...)
		}
	}
	for _, have := range b.Outside {
		issue(have.Repo, have.Number, "... on Issue { state } ... on PullRequest { state }", func(g *gqlNode) bool {
			return g.State == have.State
		})
	}
	return out
}

// hitsAliases repeats a parent's Part of searches, first page only: more hits than that count as changed.
func hitsAliases(of int, have BaselineIssue) []checkAlias {
	parent := &TreeNode{Repo: have.Repo, Number: have.Number, URL: have.URL}
	var out []checkAlias
	for i, q := range partOfSearches(parent) {
		out = append(out, checkAlias{of: of, search: true, vars: []string{q},
			text: func(v []string) string {
				return fmt.Sprintf("search(query: %s, type: ISSUE_ADVANCED, first: 100) { nodes { %s } %s }", v[0], hitFields, pageInfo)
			},
			verify: func(data json.RawMessage) bool {
				var d searchPage
				if json.Unmarshal(data, &d) != nil {
					return false
				}
				var hits []string
				for j := range d.Nodes {
					if partOfHit(parent, &d.Nodes[j]) {
						hits = append(hits, hitFact(&d.Nodes[j]))
					}
				}
				return !d.PageInfo.HasNextPage && slices.Equal(hits, have.Parent.Hits[i])
			}})
	}
	return out
}

// checkQuery sends one batch and marks the baselines that no longer hold.
func (c *Client) checkQuery(ctx context.Context, token string, batch []checkAlias, out []Change) error {
	var decls, roots []string
	var vars []string
	for i, a := range batch {
		names := make([]string, len(a.vars))
		for j, v := range a.vars {
			name := fmt.Sprintf("v%d_%d", i, j)
			names[j] = "$" + name
			decls = append(decls, "$"+name+": String!")
			vars = append(vars, "-f", name+"="+v)
		}
		roots = append(roots, fmt.Sprintf("a%d: %s", i, a.text(names)))
	}
	query := "query(" + strings.Join(decls, ", ") + ") {\n" + strings.Join(roots, "\n") + "\n}"
	stdout, stderr, err := c.gh(ctx, append([]string{"api", "graphql", "--hostname", c.host, "-f", "query=" + query}, vars...), c.tokenVar(), token)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, errTimeout) {
		return c.callFailed(err)
	}
	// gh exits 1 when any alias has an error, with the answers for the others on stdout.
	var body struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []gqlError                 `json:"errors"`
	}
	understood := json.Unmarshal([]byte(stdout), &body) == nil
	msg := strings.TrimPrefix(redact(strings.TrimSpace(stderr), token), "gh: ")
	if msg == "" && len(body.Errors) > 0 {
		msg = redact(body.Errors[0].Message, token)
	}
	if slices.ContainsFunc(body.Errors, func(e gqlError) bool { return rateLimitType(e.Type) }) || rateLimitMessage(msg) {
		return &rateLimitError{fmt.Errorf("Change check failed: %s", msg)}
	}
	if !understood || body.Data == nil {
		for _, m := range unreachable {
			if strings.Contains(msg, m) {
				return c.unreachableErr()
			}
		}
		if msg == "" {
			msg = "GitHub's answer was not understood"
		}
		return fmt.Errorf("Change check failed: %s", msg)
	}
	for i, a := range batch {
		alias := fmt.Sprintf("a%d", i)
		data := body.Data[alias]
		var held struct {
			Issue json.RawMessage `json:"issueOrPullRequest"`
		}
		_ = json.Unmarshal(data, &held)
		var failed *gqlError // an error at or below the alias: what lies under it may be missing
		for _, e := range body.Errors {
			if len(e.Path) > 0 && e.Path[0] == alias {
				failed = &e
			}
		}
		gone := null(data) || !a.search && null(held.Issue)
		if gone || failed != nil {
			why, hidden := "GitHub's answer was not understood", false
			if failed != nil {
				why = redact(failed.Message, token)
				hidden = gone && !a.search && (failed.Type == "NOT_FOUND" || failed.Type == "FORBIDDEN")
			}
			if !hidden {
				out[a.of].Err = fmt.Errorf("Change check failed: %s", why)
				continue
			}
			data = nil
		}
		if !a.verify(data) {
			out[a.of].Changed = true
		}
	}
	return nil
}

func null(data json.RawMessage) bool { return len(data) == 0 || string(data) == "null" }
