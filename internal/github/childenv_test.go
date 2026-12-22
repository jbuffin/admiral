package github

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestGhLosesInheritedTokensWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, func(env []string) []string { return (&Client{env: env}).environ("GH_TOKEN", "") },
		"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN")
}
