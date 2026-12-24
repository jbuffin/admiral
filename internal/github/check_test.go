package github

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAnErrorBelowAnIssueOrSearchFailsTheCheck(t *testing.T) {
	t.Parallel()
	const hidden = `{"a0":{"issueOrPullRequest":{"updatedAt":"u","state":"OPEN","subIssues":{"totalCount":0,"nodes":[],"pageInfo":{"hasNextPage":false}},"blockedBy":{"nodes":[],"pageInfo":{"hasNextPage":false}}}},` +
		`"a1":{"nodes":[],"pageInfo":{"hasNextPage":false}},"a2":{"nodes":[],"pageInfo":{"hasNextPage":false}}}`
	for name, path := range map[string]string{
		"blockers": `["a0","issueOrPullRequest","blockedBy","nodes"]`,
		"search":   `["a1","nodes"]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			answer := filepath.Join(dir, "answer.json")
			if err := os.WriteFile(answer, []byte(`{"data":`+hidden+`,"errors":[{"message":"Something went wrong","path":`+path+`}]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			c := NewClient("github.com", "", nil, os.Environ())
			c.Gh = filepath.Join(dir, "gh")
			testexe.Write(t, c.Gh, "#!/bin/sh\ncat '"+answer+"'\nexit 1\n")
			base := &Baseline{Issues: []BaselineIssue{{URL: "https://github.com/acme/widgets/issues/1", Repo: "acme/widgets", Number: 1,
				UpdatedAt: "u", State: "OPEN", Parent: &BaselineParent{}}}}
			got, err := c.CheckChanges(context.Background(), "fake-token-work-1", []*Baseline{base})
			if err != nil {
				t.Fatal(err)
			}
			if got[0].Err == nil {
				t.Errorf("check = %+v, want it failed", got[0])
			}
		})
	}
}
