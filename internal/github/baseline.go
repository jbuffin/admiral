package github

// Baseline is what one tree read saw, for CheckChanges to compare a later answer against.
type Baseline struct {
	Issues  []BaselineIssue
	Outside []BaselineBlocker // blockers named in a body and read outside the tree
}

// BaselineIssue is one issue of the tree as it was read.
type BaselineIssue struct {
	URL       string
	Repo      string
	Number    int
	UpdatedAt string
	State     string
	Subs      int             // sub-issues GitHub counts
	Blockers  []string        // GitHub's own, as blockerFact
	Parent    *BaselineParent `json:",omitempty"` // set when its sub-issues and Part of hits were read
}

type BaselineParent struct {
	Children []string    // sub-issue URLs in order
	Hits     [2][]string // accepted Part of hits of each search, as hitFact
}

// BaselineBlocker has an empty State when the issue could not be read.
type BaselineBlocker struct {
	Repo   string
	Number int
	State  string
}

func blockerFact(url, state string) string { return url + " " + state }

func hitFact(g *gqlNode) string { return g.URL + " " + g.UpdatedAt }
