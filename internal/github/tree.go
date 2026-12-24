package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Blocker is an issue that blocks another, in or outside the tree.
type Blocker struct {
	URL    string
	Title  string
	Closed bool
	Capped bool // the stand-in for the Blocked by lines past maxBodyRefs, not an issue
}

// TreeNode is one issue of a campaign's tree, with its sub-issues in order.
type TreeNode struct {
	Number     int
	Title      string
	URL        string
	Repo       string // nameWithOwner, which may differ from the parent's
	Closed     bool
	Labels     []string
	Assignees  []string // logins; empty when nobody is assigned
	BlockedBy  []Blocker
	Body       string
	Children   []*TreeNode
	Parent     bool // GitHub says it has sub-issues, whether or not they could be read
	Unreadable int  // sub-issues GitHub counts that the read couldn't return
}

// cappedBlockerTitle is what the stand-in for the Blocked by lines past the cap says.
const cappedBlockerTitle = "More Blocked by lines than Admiral reads; check the issue"

// maxTreeDepth is GitHub's limit on sub-issue nesting.
const maxTreeDepth = 8

// A body that names more blockers than maxBodyRefs, or a tree that needs more lookups outside it than
// maxLookups, counts the rest as unreadable, which is open: any author can write a body, and each
// lookup is a gh call on the engineer's token.
const (
	maxBodyRefs = 20
	maxLookups  = 50
)

// nodeFields is what every issue answers, a sub-issue or a search hit alike; each list is read up to
// 100 long and paged when GitHub says there is more.
const nodeFields = `__typename ... on Issue { number title url state updatedAt body authorAssociation repository { nameWithOwner }
	labels(first: 100) { nodes { name } pageInfo { hasNextPage endCursor } }
	assignees(first: 20) { nodes { login } }
	blockedBy(first: 100) { nodes { url title state } pageInfo { hasNextPage endCursor } }
	subIssues(first: 1) { totalCount } }`

const pageInfo = "pageInfo { hasNextPage endCursor }"

// hitFields is what a Part of search answers: only what decides whether a hit is a child, and whether it changed.
const hitFields = `__typename ... on Issue { number url updatedAt state body authorAssociation repository { nameWithOwner } }`

// hydrateBatch is how many accepted hits one query reads.
const hydrateBatch = 50

var (
	issueQuery = `query($owner: String!, $repo: String!, $number: Int!, $after: String) {
	repository(owner: $owner, name: $repo) { issueOrPullRequest(number: $number) { __typename
	... on Issue { number title url state updatedAt body repository { nameWithOwner }
	labels(first: 100) { nodes { name } ` + pageInfo + ` }
	assignees(first: 20) { nodes { login } }
	blockedBy(first: 100) { nodes { url title state } ` + pageInfo + ` }
	subIssues(first: 100, after: $after) { totalCount nodes { ` + nodeFields + ` } ` + pageInfo + ` } } } } }`

	labelsQuery = `query($owner: String!, $repo: String!, $number: Int!, $after: String) {
	repository(owner: $owner, name: $repo) { issueOrPullRequest(number: $number) {
	... on Issue { labels(first: 100, after: $after) { nodes { name } ` + pageInfo + ` } } } } }`

	blockedByQuery = `query($owner: String!, $repo: String!, $number: Int!, $after: String) {
	repository(owner: $owner, name: $repo) { issueOrPullRequest(number: $number) {
	... on Issue { blockedBy(first: 100, after: $after) { nodes { url title state } ` + pageInfo + ` } } } } }`

	blockerQuery = `query($owner: String!, $repo: String!, $number: Int!) {
	repository(owner: $owner, name: $repo) { issueOrPullRequest(number: $number) {
	__typename ... on Issue { url title state } ... on PullRequest { url title state } } } }`

	partOfQuery = `query($q: String!, $after: String) {
	search(query: $q, type: ISSUE_ADVANCED, first: 100, after: $after) { nodes { ` + hitFields + ` } ` + pageInfo + ` } }`

	partOfBothQuery = `query($q0: String!, $q1: String!) {
	s0: search(query: $q0, type: ISSUE_ADVANCED, first: 100) { nodes { ` + hitFields + ` } ` + pageInfo + ` }
	s1: search(query: $q1, type: ISSUE_ADVANCED, first: 100) { nodes { ` + hitFields + ` } ` + pageInfo + ` } }`
)

type pageInfoJSON struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

type searchPage struct {
	Nodes    []gqlNode    `json:"nodes"`
	PageInfo pageInfoJSON `json:"pageInfo"`
}

type gqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Path    []any  `json:"path"`
}

type gqlNode struct {
	Typename   string `json:"__typename"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      string `json:"state"`
	UpdatedAt  string `json:"updatedAt"`
	Body       string `json:"body"`
	Author     string `json:"authorAssociation"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	Labels struct {
		Nodes    []struct{ Name string } `json:"nodes"`
		PageInfo pageInfoJSON            `json:"pageInfo"`
	} `json:"labels"`
	Assignees struct {
		Nodes []struct{ Login string } `json:"nodes"`
	} `json:"assignees"`
	BlockedBy struct {
		Nodes    []struct{ URL, Title, State string } `json:"nodes"`
		PageInfo pageInfoJSON                         `json:"pageInfo"`
	} `json:"blockedBy"`
	SubIssues struct {
		TotalCount int          `json:"totalCount"`
		Nodes      []gqlNode    `json:"nodes"`
		PageInfo   pageInfoJSON `json:"pageInfo"`
	} `json:"subIssues"`
}

func (g *gqlNode) treeNode() *TreeNode {
	n := &TreeNode{Number: g.Number, Title: g.Title, URL: g.URL, Repo: g.Repository.NameWithOwner,
		Closed: g.State == "CLOSED", Body: g.Body}
	for _, l := range g.Labels.Nodes {
		n.Labels = append(n.Labels, l.Name)
	}
	for _, a := range g.Assignees.Nodes {
		n.Assignees = append(n.Assignees, a.Login)
	}
	for _, b := range g.BlockedBy.Nodes {
		n.BlockedBy = append(n.BlockedBy, Blocker{URL: b.URL, Title: b.Title, Closed: b.State == "CLOSED"})
	}
	return n
}

// Tree reads the issue owner/repo#number and everything under it. It never writes.
// Its errors read as the message to show, with the token redacted.
func (c *Client) Tree(ctx context.Context, token, owner, repo string, number int) (*TreeNode, error) {
	root, _, err := c.TreeBaseline(ctx, token, owner, repo, number)
	return root, err
}

// TreeBaseline is Tree, with what the read saw for a later CheckChanges.
func (c *Client) TreeBaseline(ctx context.Context, token, owner, repo string, number int) (*TreeNode, *Baseline, error) {
	r := &treeReader{c: c, ctx: ctx, token: token, seen: map[string]bool{}, placed: map[string]bool{},
		looked: map[string]*TreeNode{}, urlRefs: urlRefs(c.host), base: &Baseline{}, read: map[string]int{}}
	root, err := r.issue(owner, repo, number, 0)
	if err != nil {
		return nil, nil, err
	}
	index := map[string]*TreeNode{}
	var walk func(n *TreeNode)
	walk = func(n *TreeNode) {
		index[refKey(n.Repo, n.Number)] = n
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(root)
	for _, n := range r.pending {
		if err := r.bodyBlockers(n, index); err != nil {
			return nil, nil, err
		}
	}
	return root, r.base, nil
}

type treeReader struct {
	c       *Client
	ctx     context.Context
	token   string
	seen    map[string]bool      // issues descended into, so a loop can't recurse
	placed  map[string]bool      // issues in the tree, so a Part of hit isn't added twice
	pending []*TreeNode          // Part of children, whose Blocked by lines resolve once the tree is whole
	looked  map[string]*TreeNode // blockers read outside the tree, by repo#number
	lookups int
	urlRefs *regexp.Regexp
	base    *Baseline
	read    map[string]int // index into base.Issues, by URL
}

func refKey(repo string, number int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(number)
}

// page reads one issue's first page of sub-issues, or the page after cursor.
func (r *treeReader) page(owner, repo string, number int, after string) (*gqlNode, error) {
	args := []string{"-f", "query=" + issueQuery, "-f", "owner=" + owner, "-f", "repo=" + repo, "-F", "number=" + strconv.Itoa(number)}
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	ref := fmt.Sprintf("%s/%s#%d", owner, repo, number)
	data, err := r.c.graphql(r.ctx, r.token, ref, args)
	if err != nil {
		return nil, err
	}
	var d struct {
		Repository *struct {
			Issue *gqlNode `json:"issueOrPullRequest"`
		} `json:"repository"`
	}
	if json.Unmarshal(data, &d) != nil || d.Repository == nil || d.Repository.Issue == nil {
		return nil, r.c.notFound(ref)
	}
	n := d.Repository.Issue
	if n.Typename == "PullRequest" {
		return nil, fmt.Errorf("%s is a pull request, not an issue", ref)
	}
	if n.Typename != "Issue" {
		return nil, errors.New("Tree read failed: GitHub's answer was not understood")
	}
	return n, nil
}

func readable(g *gqlNode) bool { return g.Number != 0 && g.URL != "" }

// issue reads one issue, every page of its sub-issues, and descends into those that have their own.
// It then adds the children that name it in a "Part of" line.
func (r *treeReader) issue(owner, repo string, number, depth int) (*TreeNode, error) {
	first, err := r.page(owner, repo, number, "")
	if err != nil {
		return nil, err
	}
	r.seen[strings.ToLower(first.URL)] = true
	r.placed[refKey(first.Repository.NameWithOwner, first.Number)] = true
	subs := first.SubIssues.Nodes
	prev := ""
	for pi := first.SubIssues.PageInfo; pi.HasNextPage && pi.EndCursor != "" && pi.EndCursor != prev; {
		prev = pi.EndCursor
		next, err := r.page(owner, repo, number, pi.EndCursor)
		if err != nil {
			return nil, err
		}
		subs = append(subs, next.SubIssues.Nodes...)
		pi = next.SubIssues.PageInfo
	}
	node, err := r.finish(first)
	if err != nil {
		return nil, err
	}
	node.Parent = first.SubIssues.TotalCount > 0
	for i := range subs {
		if readable(&subs[i]) {
			r.placed[refKey(subs[i].Repository.NameWithOwner, subs[i].Number)] = true
		}
	}
	got := 0
	for i := range subs {
		s := &subs[i]
		if !readable(s) {
			continue
		}
		got++
		child, err := r.child(s, depth)
		if err != nil {
			return nil, err
		}
		node.Children = append(node.Children, child)
	}
	node.Unreadable = max(0, first.SubIssues.TotalCount-got)
	children := []string(nil)
	for i := range subs {
		children = append(children, subs[i].URL)
	}
	// Recorded before the hits are read, which add to base.Issues.
	at := r.read[first.URL]
	r.base.Issues[at].Parent = &BaselineParent{Children: children}
	if err := r.partOf(node, at, depth); err != nil {
		return nil, err
	}
	return node, nil
}

// child reads a sub-issue or a Part of hit found under a parent at depth; one with children of its own is read as a parent.
func (r *treeReader) child(g *gqlNode, depth int) (*TreeNode, error) {
	if g.SubIssues.TotalCount > 0 && depth < maxTreeDepth && !r.seen[strings.ToLower(g.URL)] {
		o, rp, _ := strings.Cut(g.Repository.NameWithOwner, "/")
		return r.issue(o, rp, g.Number, depth+1)
	}
	return r.finish(g)
}

// finish turns a node into a tree node, reading the pages of labels and blockers past the first 100.
// A node with sub-issues it didn't read, at the depth limit, is a parent with unreadable children.
func (r *treeReader) finish(g *gqlNode) (*TreeNode, error) {
	n := g.treeNode()
	at := len(r.base.Issues)
	r.read[g.URL] = at
	r.base.Issues = append(r.base.Issues, BaselineIssue{URL: g.URL, Repo: g.Repository.NameWithOwner, Number: g.Number,
		UpdatedAt: g.UpdatedAt, State: g.State, Subs: g.SubIssues.TotalCount})
	for _, b := range g.BlockedBy.Nodes {
		r.base.Issues[at].Blockers = append(r.base.Issues[at].Blockers, blockerFact(b.URL, b.State))
	}
	n.Parent = g.SubIssues.TotalCount > 0
	n.Unreadable = g.SubIssues.TotalCount
	o, rp, _ := strings.Cut(g.Repository.NameWithOwner, "/")
	prev := ""
	for pi := g.Labels.PageInfo; pi.HasNextPage && pi.EndCursor != "" && pi.EndCursor != prev; {
		prev = pi.EndCursor
		d, err := r.extra(labelsQuery, o, rp, g.Number, pi.EndCursor)
		if err != nil {
			return nil, err
		}
		for _, l := range d.Labels.Nodes {
			n.Labels = append(n.Labels, l.Name)
		}
		pi = d.Labels.PageInfo
	}
	prev = ""
	for pi := g.BlockedBy.PageInfo; pi.HasNextPage && pi.EndCursor != "" && pi.EndCursor != prev; {
		prev = pi.EndCursor
		d, err := r.extra(blockedByQuery, o, rp, g.Number, pi.EndCursor)
		if err != nil {
			return nil, err
		}
		for _, b := range d.BlockedBy.Nodes {
			n.BlockedBy = append(n.BlockedBy, Blocker{URL: b.URL, Title: b.Title, Closed: b.State == "CLOSED"})
			r.base.Issues[at].Blockers = append(r.base.Issues[at].Blockers, blockerFact(b.URL, b.State))
		}
		pi = d.BlockedBy.PageInfo
	}
	return n, nil
}

func (r *treeReader) extra(query, owner, repo string, number int, after string) (*gqlNode, error) {
	ref := fmt.Sprintf("%s/%s#%d", owner, repo, number)
	data, err := r.c.graphql(r.ctx, r.token, ref, []string{"-f", "query=" + query, "-f", "owner=" + owner,
		"-f", "repo=" + repo, "-F", "number=" + strconv.Itoa(number), "-f", "after=" + after})
	if err != nil {
		return nil, err
	}
	var d struct {
		Repository *struct {
			Issue *gqlNode `json:"issueOrPullRequest"`
		} `json:"repository"`
	}
	if json.Unmarshal(data, &d) != nil || d.Repository == nil || d.Repository.Issue == nil {
		return nil, r.c.notFound(ref)
	}
	return d.Repository.Issue, nil
}

// trusted are the authors whose "Part of" line makes an issue a child: GitHub lets only people with
// write access add a sub-issue, but anyone can open an issue that says "Part of".
var trusted = map[string]bool{"OWNER": true, "MEMBER": true, "COLLABORATOR": true}

// partOfSearches finds the issues that may name parent: in its own repo, and elsewhere under its owner.
func partOfSearches(parent *TreeNode) []string {
	owner, _, _ := strings.Cut(parent.Repo, "/")
	return []string{
		fmt.Sprintf(`repo:%s is:issue sort:created-asc "Part of #%d"`, parent.Repo, parent.Number),
		fmt.Sprintf(`user:%s is:issue sort:created-asc "Part of %s#%d"`, owner, parent.Repo, parent.Number),
	}
}

// partOfHit reports whether a search hit is a child of parent by its "Part of" line.
func partOfHit(parent *TreeNode, g *gqlNode) bool {
	bare := strings.EqualFold(g.Repository.NameWithOwner, parent.Repo)
	return g.Typename == "Issue" && readable(g) && trusted[g.Author] && partOfLine(parent, bare).MatchString(g.Body)
}

// partOf adds the children, not already in the tree, whose body says "Part of" this parent. GitHub
// caps sub-issues at 100, so a long campaign has these. A second search finds the ones filed in another
// repo of the parent's owner, which write the parent's owner/repo#n.
func (r *treeReader) partOf(parent *TreeNode, at, depth int) error {
	if parent.Repo == "" || parent.Number == 0 {
		return nil
	}
	qs := partOfSearches(parent)
	var first struct {
		S0, S1 *searchPage
	}
	if err := r.search(parent.Repo, &first, partOfBothQuery, "q0="+qs[0], "q1="+qs[1]); err != nil {
		return err
	}
	var found []gqlNode
	listed := map[string]bool{}
	for i, page := range []*searchPage{first.S0, first.S1} {
		prev := ""
		for {
			if page == nil {
				return errors.New("Tree read failed: GitHub's answer was not understood")
			}
			for j := range page.Nodes {
				g := &page.Nodes[j]
				if !partOfHit(parent, g) {
					continue
				}
				r.base.Issues[at].Parent.Hits[i] = append(r.base.Issues[at].Parent.Hits[i], hitFact(g))
				key := refKey(g.Repository.NameWithOwner, g.Number)
				if !r.placed[key] && !listed[key] {
					listed[key] = true
					found = append(found, *g)
				}
			}
			pi := page.PageInfo
			if !pi.HasNextPage || pi.EndCursor == "" || pi.EndCursor == prev {
				break
			}
			prev = pi.EndCursor
			var next struct{ Search *searchPage }
			if err := r.search(parent.Repo, &next, partOfQuery, "q="+qs[i], "after="+pi.EndCursor); err != nil {
				return err
			}
			page = next.Search
		}
	}
	for batch := range slices.Chunk(found, hydrateBatch) {
		nodes, err := r.hydrate(parent.Repo, batch)
		if err != nil {
			return err
		}
		for _, g := range nodes {
			// A hit read before this one may have put it in the tree.
			key := refKey(g.Repository.NameWithOwner, g.Number)
			if !readable(g) || r.placed[key] {
				continue
			}
			r.placed[key] = true
			n, err := r.child(g, depth)
			if err != nil {
				return err
			}
			r.pending = append(r.pending, n)
			parent.Children = append(parent.Children, n)
		}
	}
	return nil
}

func (r *treeReader) search(ref string, into any, query string, vars ...string) error {
	args := []string{"-f", "query=" + query}
	for _, v := range vars {
		args = append(args, "-f", v)
	}
	data, err := r.c.graphql(r.ctx, r.token, ref, args)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, into) != nil {
		return errors.New("Tree read failed: GitHub's answer was not understood")
	}
	return nil
}

// hydrate reads in full, in one query, the hits that joined the tree.
func (r *treeReader) hydrate(ref string, hits []gqlNode) ([]*gqlNode, error) {
	var decls, roots, args []string
	for i, g := range hits {
		o, rp, _ := strings.Cut(g.Repository.NameWithOwner, "/")
		decls = append(decls, fmt.Sprintf("$o%d: String!, $r%d: String!", i, i))
		roots = append(roots, fmt.Sprintf("h%d: repository(owner: $o%d, name: $r%d) { issueOrPullRequest(number: %d) { %s } }", i, i, i, g.Number, nodeFields))
		args = append(args, "-f", fmt.Sprintf("o%d=%s", i, o), "-f", fmt.Sprintf("r%d=%s", i, rp))
	}
	query := "query(" + strings.Join(decls, ", ") + ") {\n" + strings.Join(roots, "\n") + "\n}"
	data, err := r.c.graphql(r.ctx, r.token, ref, append([]string{"-f", "query=" + query}, args...))
	if err != nil {
		return nil, err
	}
	var d map[string]struct {
		Issue *gqlNode `json:"issueOrPullRequest"`
	}
	if json.Unmarshal(data, &d) != nil {
		return nil, errors.New("Tree read failed: GitHub's answer was not understood")
	}
	var out []*gqlNode
	for i := range hits {
		if g := d[fmt.Sprintf("h%d", i)].Issue; g != nil {
			out = append(out, g)
		}
	}
	return out, nil
}

// partOfLine matches a body line that names the parent: owner/repo#n or its URL, and #n where the
// child is in the parent's own repo.
func partOfLine(p *TreeNode, bare bool) *regexp.Regexp {
	alts := fmt.Sprintf(`%s#%d|%s`, regexp.QuoteMeta(p.Repo), p.Number, regexp.QuoteMeta(p.URL))
	if bare {
		alts = fmt.Sprintf(`#%d|`, p.Number) + alts
	}
	return regexp.MustCompile(`(?mi)^[ \t]*Part of[ \t]+(?:` + alts + `)[ \t\r]*$`)
}

var blockedByLine = regexp.MustCompile(`(?mi)^[ \t]*Blocked by:?[ \t]*(.+)$`)

// urlRefs matches an issue ref in a body: a URL on the client's host, owner/repo#n, or #n. A URL on
// another host names an issue this client can't read.
func urlRefs(host string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)https?://` + regexp.QuoteMeta(host) + `/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/(\d+)|([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#(\d+)|#(\d+)`)
}

// bodyBlockers adds the blockers a child's "Blocked by:" lines name, up to maxBodyRefs. One outside
// the tree is read so that an open blocker elsewhere still blocks; one that can't be read counts as open.
func (r *treeReader) bodyBlockers(n *TreeNode, in map[string]*TreeNode) error {
	have := map[string]bool{}
	for _, b := range n.BlockedBy {
		have[strings.ToLower(b.URL)] = true
	}
	named := map[string]bool{}
	for _, l := range blockedByLine.FindAllStringSubmatch(n.Body, -1) {
		for _, m := range r.urlRefs.FindAllStringSubmatch(l[1], -1) {
			repo, num := n.Repo, 0
			switch {
			case m[1] != "":
				repo, num = m[1], atoi(m[2])
			case m[3] != "":
				repo, num = m[3], atoi(m[4])
			default:
				num = atoi(m[5])
			}
			key := refKey(repo, num)
			if named[key] {
				continue
			}
			if len(named) == maxBodyRefs {
				n.BlockedBy = append(n.BlockedBy, Blocker{URL: n.URL, Title: cappedBlockerTitle, Capped: true})
				return nil
			}
			named[key] = true
			b, err := r.blocker(repo, num, in)
			if err != nil {
				return err
			}
			if have[strings.ToLower(b.URL)] {
				continue
			}
			have[strings.ToLower(b.URL)] = true
			n.BlockedBy = append(n.BlockedBy, Blocker{URL: b.URL, Title: b.Title, Closed: b.Closed})
		}
	}
	return nil
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// blocker finds an issue a body names: in the tree, else one light read, else an open stand-in.
func (r *treeReader) blocker(repo string, number int, in map[string]*TreeNode) (*TreeNode, error) {
	key := refKey(repo, number)
	if n := in[key]; n != nil {
		return n, nil
	}
	if n := r.looked[key]; n != nil {
		return n, nil
	}
	unreadable := &TreeNode{Number: number, Repo: repo, URL: fmt.Sprintf("https://%s/%s/issues/%d", r.c.host, repo, number)}
	// A number past a GraphQL Int names no issue and would fail any query that held it.
	if r.lookups >= maxLookups || number > math.MaxInt32 {
		r.looked[key] = unreadable
		return unreadable, nil
	}
	r.lookups++
	o, rp, _ := strings.Cut(repo, "/")
	n, state, err := r.light(o, rp, number)
	switch {
	case err != nil && (r.ctx.Err() != nil || GraphQLRateLimited(err)):
		return nil, err
	case err != nil:
		n = unreadable
	}
	r.base.Outside = append(r.base.Outside, BaselineBlocker{Repo: repo, Number: number, State: state})
	r.looked[key] = n
	return n, nil
}

func (r *treeReader) light(owner, repo string, number int) (*TreeNode, string, error) {
	ref := fmt.Sprintf("%s/%s#%d", owner, repo, number)
	data, err := r.c.graphql(r.ctx, r.token, ref, []string{"-f", "query=" + blockerQuery, "-f", "owner=" + owner,
		"-f", "repo=" + repo, "-F", "number=" + strconv.Itoa(number)})
	if err != nil {
		return nil, "", err
	}
	var d struct {
		Repository *struct {
			Issue *gqlNode `json:"issueOrPullRequest"`
		} `json:"repository"`
	}
	if json.Unmarshal(data, &d) != nil || d.Repository == nil || d.Repository.Issue == nil || d.Repository.Issue.URL == "" {
		return nil, "", r.c.notFound(ref)
	}
	g := d.Repository.Issue
	return &TreeNode{Number: number, Repo: repo, Title: g.Title, URL: g.URL, Closed: g.State != "OPEN"}, g.State, nil
}

// graphql runs one query and returns its data object. ref names the issue for the messages.
func (c *Client) graphql(ctx context.Context, token, ref string, vars []string) (json.RawMessage, error) {
	args := append([]string{"api", "graphql", "--hostname", c.host}, vars...)
	out, stderr, err := c.gh(ctx, args, c.tokenVar(), token)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, errTimeout) {
		return nil, c.callFailed(err)
	}
	var body struct {
		Data   json.RawMessage `json:"data"`
		Errors []gqlError      `json:"errors"`
	}
	decoded := json.Unmarshal([]byte(out), &body) == nil
	limited := slices.ContainsFunc(body.Errors, func(e gqlError) bool { return rateLimitType(e.Type) })
	if err != nil {
		msg := redact(strings.TrimSpace(stderr), token)
		if msg = strings.TrimPrefix(msg, "gh: "); msg == "" {
			msg = "gh exited"
			if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
				msg = fmt.Sprintf("gh exited with status %d", ee.ExitCode())
			}
		}
		if limited {
			return nil, &rateLimitError{fmt.Errorf("Tree read failed: %s", msg)}
		}
		return nil, c.treeError(ref, msg)
	}
	if !decoded {
		return nil, errors.New("Tree read failed: GitHub's answer was not JSON")
	}
	if limited {
		return nil, &rateLimitError{fmt.Errorf("Tree read failed: %s", redact(body.Errors[0].Message, token))}
	}
	// Errors beside data, such as a blocker in a repo the token can't see, leave the rest readable.
	if len(body.Data) == 0 || string(body.Data) == "null" {
		if len(body.Errors) > 0 {
			e := body.Errors[0]
			if e.Type == "NOT_FOUND" {
				return nil, c.notFound(ref)
			}
			return nil, c.treeError(ref, redact(e.Message, token))
		}
		return nil, errors.New("Tree read failed: GitHub's answer was not understood")
	}
	return body.Data, nil
}

type notFoundError struct{ ref string }

func (e *notFoundError) Error() string {
	return fmt.Sprintf("%s was not found, or you don't have access to it", e.ref)
}

// IsNotFound reports an error that says the issue is missing or unreadable, as opposed to a read that failed.
func IsNotFound(err error) bool {
	var nf *notFoundError
	return errors.As(err, &nf)
}

func (c *Client) notFound(ref string) error { return &notFoundError{ref} }

// treeError turns gh's or GraphQL's message into one to show.
func (c *Client) treeError(ref, msg string) error {
	for _, m := range unreachable {
		if strings.Contains(msg, m) {
			return c.unreachableErr()
		}
	}
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "could not resolve") || strings.Contains(lower, "not_found") ||
		strings.Contains(lower, "not found") || strings.Contains(lower, "http 404"):
		return c.notFound(ref)
	case strings.Contains(lower, "http 403") || strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "saml") || strings.Contains(lower, "protected"):
		return fmt.Errorf("You don't have access to %s: %s", ref, msg)
	}
	return fmt.Errorf("Tree read failed: %s", msg)
}
