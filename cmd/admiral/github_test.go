// Tests that `admiral github` reaches its command.
package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/cli"
)

func TestGitHubIsACommandWithItsOwnUsage(t *testing.T) {
	err := run([]string{"github"})
	var usage *cli.UsageError
	if !errors.As(err, &usage) || !strings.HasPrefix(usage.Msg, "usage: admiral github") {
		t.Errorf("admiral github = %v, want its usage", err)
	}
	for _, want := range []string{"prs", "--watch", "--interval", "--json", "limit", "--wait"} {
		if !strings.Contains(cli.Usage("github"), want) {
			t.Errorf("usage %q does not name %s", cli.Usage("github"), want)
		}
	}
}
