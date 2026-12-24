// What the tree read asks GitHub for when it looks for Part-of children, and how it reads a rate limit.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type searchSent struct {
	request      int
	query, after string
	paths        []string
}

// requestCount is how many GraphQL requests gh was asked to send.
func (g *treeGH) requestCount(t *testing.T) int {
	t.Helper()
	return len(g.logged(t))
}

func (g *treeGH) logged(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(g.dir, "graphql.log"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// searches lists every search sent, in order, with the request that carried it.
func (g *treeGH) searches(t *testing.T) []searchSent {
	t.Helper()
	var out []searchSent
	for i, line := range g.logged(t) {
		var req struct {
			Roots []struct {
				Field string         `json:"field"`
				Args  map[string]any `json:"args"`
				Paths []string       `json:"paths"`
			} `json:"roots"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		for _, root := range req.Roots {
			if root.Field == "search" {
				q, _ := root.Args["query"].(string)
				after, _ := root.Args["after"].(string)
				out = append(out, searchSent{i, q, after, root.Paths})
			}
		}
	}
	return out
}

func numbers(nodes []*TreeNode) []int {
	var out []int
	for _, n := range nodes {
		out = append(out, n.Number)
	}
	return out
}

const rich = `"labels":{"nodes":[{"name":"ready-for-agent"}],"pageInfo":{"hasNextPage":false,"endCursor":null}},"assignees":{"nodes":[{"login":"sam"}]},` +
	`"blockedBy":{"nodes":[{"url":"https://github.com/acme/campaign/issues/2","title":"Issue 2","state":"OPEN"}],"pageInfo":{"hasNextPage":false,"endCursor":null}},`

func richHit(n int) string {
	node := issueJSON("acme/campaign", n, "OPEN", "Part of #1", rich)
	node = strings.Replace(node, `"labels":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}},"assignees":{"nodes":[]},`, "", 1)
	return node
}

func oneSub() string {
	return withSubs(issueJSON("acme/campaign", 1, "OPEN", "", noBlockers), 1, issueJSON("acme/campaign", 2, "OPEN", "Part of #1", noBlockers))
}

func TestTreeAsksAParentsTwoPartOfSearchesInOneRequestForDecidingFieldsOnly(t *testing.T) {
	g := newTreeGH(t, map[string]string{
		"acme_campaign_1.json": issueAnswer(issueJSON("acme/campaign", 1, "OPEN", "", noBlockers)),
		"search.json":          searchAnswer(),
	})
	treeOf(t, g)
	searches := g.searches(t)
	if len(searches) != 2 || searches[0].request != searches[1].request {
		t.Errorf("%d searches, in requests of their own", len(searches))
	}
	if n := g.requestCount(t); n != 2 {
		t.Errorf("a parent with no hits took %d requests, want its read and one search", n)
	}
	for _, s := range searches {
		var heavy []string
		for _, p := range s.paths {
			for _, name := range []string{"nodes.labels", "nodes.assignees", "nodes.blockedBy", "nodes.subIssues"} {
				if p == name {
					heavy = append(heavy, p)
				}
			}
		}
		if len(heavy) != 0 {
			t.Errorf("the search %q asks for %v of every hit", s.query, heavy)
		}
	}
}

func TestTreeAsksOnceMoreForAllTheAcceptedHits(t *testing.T) {
	g := newTreeGH(t, map[string]string{
		"acme_campaign_1.json": issueAnswer(oneSub()),
		"search.json": searchAnswer(
			issueJSON("acme/campaign", 2, "OPEN", "Part of #1", noBlockers), // already a sub-issue
			richHit(60), withAssociation(richHit(63), "NONE"), richHit(61), richHit(62),
		),
	})
	tree := treeOf(t, g)
	if got := numbers(tree.Children); !slices.Equal(got, []int{2, 60, 61, 62}) {
		t.Fatalf("children = %v", got)
	}
	for _, c := range tree.Children[1:] {
		if !slices.Equal(c.Labels, []string{"ready-for-agent"}) || !slices.Equal(c.Assignees, []string{"sam"}) || len(c.BlockedBy) != 1 {
			t.Errorf("#%d has labels %v, assignees %v, blockers %v", c.Number, c.Labels, c.Assignees, c.BlockedBy)
		}
	}
	if n := g.requestCount(t); n != 3 {
		t.Errorf("%d requests, want the parent's read, one search and one for the three accepted hits", n)
	}
	if searches := g.searches(t); len(searches) != 2 || searches[0].request != searches[1].request {
		t.Errorf("%d searches, want the two in one request", len(searches))
	}
}

func TestTreeAsksNothingMoreForHitsItRejectsOrAlreadyHas(t *testing.T) {
	g := newTreeGH(t, map[string]string{
		"acme_campaign_1.json": issueAnswer(oneSub()),
		"search.json": searchAnswer(
			issueJSON("acme/campaign", 2, "OPEN", "Part of #1", noBlockers),
			withAssociation(richHit(63), "NONE"),
			issueJSON("acme/campaign", 64, "OPEN", "mentions Part of #1 in passing", noBlockers),
		),
	})
	treeOf(t, g)
	if n := g.requestCount(t); n != 2 {
		t.Errorf("%d requests, want the parent's read and one search", n)
	}
}

func TestTreeKeepsTheRepoSearchsHitsBeforeTheOwnerSearchs(t *testing.T) {
	hit := func(repo string, n int) string {
		return issueJSON(repo, n, "OPEN", "Part of acme/campaign#1", noBlockers)
	}
	g := newTreeGH(t, map[string]string{
		"acme_campaign_1.json": issueAnswer(issueJSON("acme/campaign", 1, "OPEN", "", noBlockers)),
		"search_repo.json":     `{"data":{"search":{"nodes":[` + hit("acme/campaign", 60) + `],"pageInfo":{"hasNextPage":true,"endCursor":"S1"}}}}`,
		"search_repo_S1.json":  searchAnswer(hit("acme/campaign", 61)),
		"search_user.json":     searchAnswer(hit("acme/other", 70)),
	})
	if got := numbers(treeOf(t, g).Children); !slices.Equal(got, []int{60, 61, 70}) {
		t.Errorf("children = %v, want the repo search's pages and then the owner search's", got)
	}
	searches := g.searches(t)
	if len(searches) != 3 || searches[0].request != searches[1].request {
		t.Errorf("%d searches, want both first pages in one request and then the repo search's second page", len(searches))
	}
}

func TestGraphQLRateLimitedKnowsARateLimit(t *testing.T) {
	treeErr := func(t *testing.T, file, body string) error {
		g := newTreeGH(t, nil)
		if err := os.WriteFile(filepath.Join(g.dir, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := g.client("github.com").Tree(context.Background(), "fake-token-work-2", "acme", "campaign", 1)
		if err == nil {
			t.Fatal("the read succeeded")
		}
		return err
	}
	for _, tc := range []struct {
		name, file, body string
		want             bool
	}{
		{"type RATE_LIMIT", "ratelimit", "RATE_LIMIT", true},
		{"type RATE_LIMITED", "ratelimit", "RATE_LIMITED", true},
		{"type in an answer gh accepts", "resp/acme_campaign_1.json", `{"data":null,"errors":[{"type":"RATE_LIMIT","message":"slow down"}]}`, true},
		{"only stderr", "graphql.fail", "gh: API rate limit exceeded for user ID 1.", true},
		{"not found", "resp/acme_campaign_1.notfound", "", false},
		{"server error", "graphql.fail", "gh: HTTP 502", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := treeErr(t, tc.file, tc.body); GraphQLRateLimited(err) != tc.want {
				t.Errorf("GraphQLRateLimited(%q) = %t, want %t", err, !tc.want, tc.want)
			}
		})
	}
	if GraphQLRateLimited(nil) || GraphQLRateLimited(errors.New("boom")) {
		t.Error("an unrelated error counts as a rate limit")
	}
}
