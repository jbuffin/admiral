// The GraphQL reads of `admiral github`. They go through gh with the environment untouched, so a ship reads as
// itself and Admiral never handles its token.
package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/cadence"
	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	githubCallTimeout = 30 * time.Second
	githubLimitCap    = 65 * time.Minute
	githubContexts    = 100
)

var (
	errHourlyLimit = errors.New("GitHub's API rate limit is used up")
	errLimitGaveUp = fmt.Errorf("GitHub's API rate limit still refused after %d minutes; giving up", int(githubLimitCap/time.Minute))
)

var githubFields = fmt.Sprintf(`fragment pr on PullRequest { state isDraft headRefName baseRefName headRefOid mergeable mergeStateStatus
commits(last: 1) { nodes { commit { oid statusCheckRollup { state contexts(first: %d) {
pageInfo { hasNextPage } checkRunCountsByState { state count } statusContextCountsByState { state count }
nodes { __typename ... on CheckRun { name status conclusion } ... on StatusContext { context state } } } } } } } }`, githubContexts)

// githubPR is one pull request as read; Error stands in for every other field when GitHub did not give it.
type githubPR struct {
	URL               string   `json:"url"`
	State             string   `json:"state"`
	IsDraft           bool     `json:"isDraft"`
	HeadRefName       string   `json:"headRefName"`
	BaseRefName       string   `json:"baseRefName"`
	HeadRefOid        string   `json:"headRefOid"`
	Mergeable         string   `json:"mergeable"`
	MergeStateStatus  string   `json:"mergeStateStatus"`
	StatusCheckRollup string   `json:"statusCheckRollup"`
	FailingChecks     []string `json:"failingChecks"`
	PendingChecks     []string `json:"pendingChecks"`
	CheckNamesCut     bool     `json:"checkNamesCut"`
	// PendingCheckCount is set only when more checks are pending than are named.
	PendingCheckCount int    `json:"pendingCheckCount,omitempty"`
	Error             string `json:"error,omitempty"`
}

func (p githubPR) pending() bool {
	return p.PendingCheckCount > 0 || len(p.PendingChecks) > 0 || p.StatusCheckRollup == "PENDING" || p.StatusCheckRollup == "EXPECTED"
}

// githubReader reads for one run of the command and waits out the hourly limit.
type githubReader struct {
	clock    cadence.Clock
	errOut   io.Writer
	interval time.Duration
	// refusedSince is the first refusal since every pull request was last read.
	refusedSince time.Time
	said         bool
}

// pause waits for reset, and at least one interval: a zero or past reset, or one GitHub refuses anyway, still waits.
func (r *githubReader) pause(reset time.Time) error {
	now := r.clock.Now()
	if r.refusedSince.IsZero() {
		r.refusedSince = now
	}
	left := r.refusedSince.Add(githubLimitCap).Sub(now)
	if left <= 0 {
		return errLimitGaveUp
	}
	wait := min(max(r.interval, reset.Sub(now)), left)
	if !r.said {
		r.said = true
		fmt.Fprintf(r.errOut, "admiral: GitHub's API rate limit is used up; waiting until %s\n", now.Add(wait).UTC().Format(time.RFC3339))
	}
	<-r.clock.After(wait)
	return nil
}

// pullRequests answers in the order of urls, which the caller has checked against ships.PRURL. After a limit wait it
// starts over, so no pull request in the answer was read before the wait.
func (r *githubReader) pullRequests(urls []string) ([]githubPR, error) {
	for {
		prs, err := readBatches(urls)
		if errors.Is(err, errHourlyLimit) {
			l, lerr := readLimit()
			if lerr != nil && !errors.Is(lerr, errHourlyLimit) {
				return nil, lerr
			}
			if l.Remaining > 0 {
				l.ResetAt = time.Time{}
			}
			if err := r.pause(l.ResetAt); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		r.refusedSince = time.Time{}
		return prs, nil
	}
}

func readBatches(urls []string) ([]githubPR, error) {
	var all []githubPR
	for batch := range slices.Chunk(urls, githubBatch) {
		prs, err := readBatch(batch)
		if err != nil {
			return nil, err
		}
		all = append(all, prs...)
	}
	return all, nil
}

func readBatch(urls []string) ([]githubPR, error) {
	var q strings.Builder
	q.WriteString("query {")
	for i, u := range urls {
		m := ships.PRURL.FindStringSubmatch(u)
		fmt.Fprintf(&q, " p%d: repository(owner: %q, name: %q) { pullRequest(number: %s) { ...pr } }", i, m[1], m[2], m[3])
	}
	q.WriteString(" } ")
	q.WriteString(githubFields)
	data, refused, err := githubQuery(q.String())
	if err != nil {
		return nil, err
	}

	problems := map[string]string{}
	for _, e := range refused {
		alias := ""
		if len(e.Path) > 0 {
			alias, _ = e.Path[0].(string)
		}
		if _, ours := data[alias]; !ours {
			return nil, errors.New(titleLine(e.Message))
		}
		// A missing repository ends the path at the alias, a missing pull request one step further.
		if e.Type == "NOT_FOUND" && len(e.Path) <= 2 {
			problems[alias] = "not found"
		} else {
			problems[alias] = cmp.Or(titleLine(e.Message), "GitHub refused this pull request")
		}
	}

	prs := make([]githubPR, len(urls))
	for i, u := range urls {
		alias := fmt.Sprintf("p%d", i)
		if problem, failed := problems[alias]; failed {
			prs[i] = githubPR{URL: u, FailingChecks: []string{}, PendingChecks: []string{}, Error: problem}
			continue
		}
		var repo struct {
			PullRequest *githubNode `json:"pullRequest"`
		}
		if err := json.Unmarshal(data[alias], &repo); err != nil || repo.PullRequest == nil {
			return nil, fmt.Errorf("GitHub's answer did not hold %s", u)
		}
		prs[i] = repo.PullRequest.pr(u)
	}
	return prs, nil
}

type githubStateCount struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

type githubNode struct {
	State, HeadRefName, BaseRefName, HeadRefOid, Mergeable, MergeStateStatus string
	IsDraft                                                                  bool
	Commits                                                                  struct {
		Nodes []struct {
			Commit struct {
				Oid               string
				StatusCheckRollup *struct {
					State    string
					Contexts struct {
						PageInfo                   struct{ HasNextPage bool }
						CheckRunCountsByState      []githubStateCount
						StatusContextCountsByState []githubStateCount
						Nodes                      []struct {
							Typename                                 string `json:"__typename"`
							Name, Status, Conclusion, Context, State string
						}
					}
				}
			}
		}
	}
}

// pr names every check GitHub would not count as green, superseded runs included.
func (n *githubNode) pr(url string) githubPR {
	p := githubPR{URL: url, State: titleLine(n.State), IsDraft: n.IsDraft, HeadRefName: titleLine(n.HeadRefName),
		BaseRefName: titleLine(n.BaseRefName), HeadRefOid: titleLine(n.HeadRefOid), Mergeable: titleLine(n.Mergeable),
		MergeStateStatus: titleLine(n.MergeStateStatus), FailingChecks: []string{}, PendingChecks: []string{}}
	for _, c := range n.Commits.Nodes {
		// The list can lag a push, and an older commit's checks say nothing about this head.
		if c.Commit.Oid != n.HeadRefOid {
			p.StatusCheckRollup = "PENDING"
			continue
		}
		rollup := c.Commit.StatusCheckRollup
		if rollup == nil {
			continue
		}
		p.StatusCheckRollup = titleLine(rollup.State)
		p.CheckNamesCut = rollup.Contexts.PageInfo.HasNextPage
		counted := 0
		for _, s := range slices.Concat(rollup.Contexts.CheckRunCountsByState, rollup.Contexts.StatusContextCountsByState) {
			switch s.State {
			case "IN_PROGRESS", "PENDING", "QUEUED", "WAITING", "EXPECTED":
				counted += s.Count
			}
		}
		for _, x := range rollup.Contexts.Nodes {
			name, state := titleLine(x.Name), titleLine(x.Conclusion)
			unfinished := x.Status != "COMPLETED"
			if x.Typename == "StatusContext" {
				name, state = titleLine(x.Context), titleLine(x.State)
				unfinished = state == "PENDING" || state == "EXPECTED"
			}
			switch {
			case unfinished:
				p.PendingChecks = append(p.PendingChecks, name)
			case state != "SUCCESS" && state != "NEUTRAL" && state != "SKIPPED":
				p.FailingChecks = append(p.FailingChecks, name+" ("+state+")")
			}
		}
		if p.CheckNamesCut && counted > len(p.PendingChecks) {
			p.PendingCheckCount = counted
		}
	}
	return p
}

type githubRateLimit struct {
	Used      int       `json:"used"`
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

// readLimit's dry run is answered with the true figures and costs nothing.
func readLimit() (githubRateLimit, error) {
	var l githubRateLimit
	data, refused, err := githubQuery("query { rateLimit(dryRun: true) { cost used remaining resetAt } }")
	if err != nil {
		return l, err
	}
	if len(refused) > 0 {
		return l, errors.New(titleLine(refused[0].Message))
	}
	if err := json.Unmarshal(data["rateLimit"], &l); err != nil || l.ResetAt.IsZero() {
		return githubRateLimit{}, errors.New("GitHub's answer did not hold the rate limit")
	}
	return l, nil
}

type githubError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Path    []any  `json:"path"`
}

// githubQuery answers with whatever data came back and the errors beside it: gh exits 1 on any GraphQL error, even
// with good data, so the answer is read before the exit code.
func githubQuery(query string) (map[string]json.RawMessage, []githubError, error) {
	ctx, cancel := context.WithTimeout(context.Background(), githubCallTimeout)
	defer cancel()
	cmd := childenv.Command(ctx, "gh", "api", "graphql", "--hostname", "github.com", "-f", "query="+query)
	// gh's own children can hold the pipes open after the kill.
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, nil, fmt.Errorf("gh did not answer in %s", githubCallTimeout)
	}
	var body struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []githubError              `json:"errors"`
	}
	if json.Unmarshal(stdout.Bytes(), &body) != nil {
		body.Data, body.Errors = nil, nil
	}
	said := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "gh: ")
	if err := githubRefusal(said, body.Errors); err != nil {
		return nil, nil, err
	}
	if body.Data != nil {
		return body.Data, body.Errors, nil
	}
	if len(body.Errors) > 0 {
		said = body.Errors[0].Message
	}
	switch {
	case said != "":
		return nil, nil, errors.New(titleLine(said))
	case runErr != nil:
		return nil, nil, fmt.Errorf("gh: %w", runErr)
	}
	return nil, nil, errors.New("GitHub's answer was not understood")
}

// githubRefusal tells the two rate limits apart; nil for anything else.
func githubRefusal(said string, refused []githubError) error {
	typed, limited := false, false
	texts := []string{said}
	for _, e := range refused {
		texts = append(texts, e.Message)
		typed = typed || e.Type != ""
		limited = limited || e.Type == "RATE_LIMIT" || e.Type == "RATE_LIMITED"
	}
	for _, t := range texts {
		// A secondary limit can carry the hourly type, and waiting for the reset would not lift it.
		if strings.Contains(strings.ToLower(t), "secondary rate limit") {
			return errors.New(titleLine(t))
		}
	}
	if limited || !typed && strings.Contains(strings.Join(texts, "\n"), "API rate limit") {
		return errHourlyLimit
	}
	return nil
}
