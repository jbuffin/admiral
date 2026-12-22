// ItemStates reads pull requests and issues in one query and keeps what GitHub did answer.
package github

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"
)

// itemGH answers each `alias: repository(...) { issueOrPullRequest(number: N)` of a query by the repository and number:
// numbers under 100 are pull requests (7 merged, 8 closed, others open), the rest issues (101 closed, others open).
// Repository "hidden" is NOT_FOUND, "walled" is FORBIDDEN, and number 404 is an item GitHub does not have.
func itemGH(t *testing.T) (cl *Client, calls func() int, query func() string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "gh")
	log := filepath.Join(dir, "calls")
	asked := filepath.Join(dir, "query")
	script := `#!/bin/sh
if [ "$1" = auth ]; then echo fake-token-work-2; exit 0; fi
echo call >> "` + log + `"
q=""
for a in "$@"; do case "$a" in query=*) q=${a#query=};; esac; done
printf '%s\n' "$q" >> "` + asked + `"
printf '%s\n' "$q" | grep -oE '[A-Za-z_][A-Za-z0-9_]*: *repository\(owner: *"[^"]*", *name: *"[^"]*"\) *\{ *issueOrPullRequest\(number: *[0-9]+' | {
data=""; errs=""; code=0
while IFS= read -r line; do
	alias=${line%%:*}
	name=${line#*name:}; name=${name#*\"}; name=${name%%\"*}
	n=${line##*[!0-9]}
	node=""
	if [ "$name" = hidden ]; then errs="$errs,{\"type\":\"NOT_FOUND\",\"path\":[\"$alias\"]}"; node=null
	elif [ "$name" = walled ]; then errs="$errs,{\"type\":\"FORBIDDEN\",\"path\":[\"$alias\"]}"; node=null
	elif [ "$n" = 404 ]; then errs="$errs,{\"type\":\"NOT_FOUND\",\"path\":[\"$alias\",\"issueOrPullRequest\"]}"; node='{"issueOrPullRequest":null}'
	else
		kind=Issue; state=OPEN
		if [ "$n" -lt 100 ]; then kind=PullRequest; fi
		if [ "$n" = 7 ]; then state=MERGED; fi
		if [ "$n" = 8 ] || [ "$n" = 101 ]; then state=CLOSED; fi
		node="{\"issueOrPullRequest\":{\"__typename\":\"$kind\",\"state\":\"$state\"}}"
	fi
	data="$data,\"$alias\":$node"
done
if [ -n "$errs" ]; then code=1; errs=",\"errors\":[${errs#,}]"; fi
printf '{"data":{%s}%s}\n' "${data#,}" "$errs"
exit $code
}
`
	testexe.Write(t, bin, script)
	cl = NewClient("github.com", "", nil, os.Environ())
	cl.Gh = bin
	return cl, func() int {
			b, _ := os.ReadFile(log)
			return strings.Count(string(b), "call")
		}, func() string {
			b, _ := os.ReadFile(asked)
			return string(b)
		}
}

func acmeItem(repo, kind string, n int) string {
	return "https://github.com/acme/" + repo + "/" + kind + "/" + strconv.Itoa(n)
}

func TestItemStatesReadsManyPullRequestsAndIssuesInOneCall(t *testing.T) {
	t.Parallel()
	cl, calls, query := itemGH(t)
	want := map[string]string{
		acmeItem("widgets", "pull", 7):     "MERGED",
		acmeItem("widgets", "pull", 8):     "CLOSED",
		acmeItem("widgets", "issues", 101): "CLOSED",
		acmeItem("widgets", "issues", 102): "OPEN",
		acmeItem("app", "issues", 9):       "OPEN", // a pull request written as an issue
	}
	for n := 20; n < 50; n++ {
		want[acmeItem("widgets", "pull", n)] = "OPEN"
	}
	var urls []string
	for u := range want {
		urls = append(urls, u)
	}

	got, err := cl.ItemStates(context.Background(), urls)
	if err != nil {
		t.Fatalf("ItemStates: %v", err)
	}
	for u, state := range want {
		if got[u] != state {
			t.Errorf("%s = %q, want %q", u, got[u], state)
		}
	}
	if n := calls(); n != 1 {
		t.Errorf("gh calls = %d, want 1 for %d URLs", n, len(urls))
	}
	// The fake answers a state whatever is selected; GitHub gives only what the query asks for.
	for _, kind := range []string{"Issue", "PullRequest"} {
		if !regexp.MustCompile(`on ` + kind + `\s*\{[^}]*\bstate\b`).MatchString(query()) {
			t.Errorf("query does not ask for the state of %s: %s", kind, query())
		}
	}
}

func TestItemStatesKeepsTheOtherAnswersWhenARepositoryOrAnItemGoesUnanswered(t *testing.T) {
	t.Parallel()
	cl, _, _ := itemGH(t)
	merged := acmeItem("widgets", "pull", 7)
	unanswered := []string{acmeItem("hidden", "pull", 1), acmeItem("walled", "issues", 101), acmeItem("widgets", "issues", 404)}

	got, err := cl.ItemStates(context.Background(), append([]string{merged}, unanswered...))
	if err != nil {
		t.Fatalf("ItemStates: %v, want the answered ones and no error", err)
	}
	if got[merged] != "MERGED" {
		t.Errorf("%s = %q, want MERGED", merged, got[merged])
	}
	for _, u := range unanswered {
		if state, ok := got[u]; ok {
			t.Errorf("%s = %q, want it left out", u, state)
		}
	}
}

func TestItemStatesFailsWhenGitHubGivesNoData(t *testing.T) {
	cases := []struct{ name, stdout, stderr string }{
		{"no output", "", "gh: API rate limit exceeded"},
		{"errors and no data", `{"data":null,"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`, "gh: API rate limit exceeded"},
		{"an error with no path beside a null item", `{"data":{"u0":null},"errors":[{"type":"RATE_LIMITED"}]}`, "gh: API rate limit exceeded"},
	}
	for _, c := range cases {
		cl := cannedGH(t, c.stdout, 1, c.stderr)
		got, err := cl.ItemStates(context.Background(), []string{acmeItem("widgets", "pull", 7)})
		if err == nil {
			t.Errorf("%s: ItemStates = %v and no error", c.name, got)
			continue
		}
		if !strings.Contains(err.Error(), "rate limit") || strings.Contains(err.Error(), "fake-token-work-2") {
			t.Errorf("%s: error %q, want it to say why without the token", c.name, err)
		}
	}
}

func TestItemStatesSaysGitHubIsSlowWhenTimeRunsOutBeforeTheQuery(t *testing.T) {
	cl, _, _ := itemGH(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Time{})
	defer cancel()

	_, err := cl.ItemStates(ctx, []string{acmeItem("widgets", "pull", 7)})
	if !IsSlow(err) {
		t.Errorf("ItemStates = %v, want the answer for a call that took too long", err)
	}
}
