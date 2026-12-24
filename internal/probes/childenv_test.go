package probes

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestProbesLoseAShipsVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	for name, scrub := range map[string]func([]string) []string{
		"fence":      fenceEnv,
		"guard":      func(env []string) []string { return probeEnv(env, "bin", "dir", "nonce") },
		"restricted": func(env []string) []string { return restrictedEnv(env, "bin", "tmp", "clone") },
	} {
		t.Run(name, func(t *testing.T) { childenvtest.Scrubs(t, scrub, "CLAUDECODE", "ADMIRAL_SHIP") })
	}
}

func TestARestrictedProbeLosesTokensWhateverTheirCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, func(env []string) []string { return restrictedEnv(env, "bin", "tmp", "clone") }, "GH_TOKEN", "GITHUB_TOKEN")
}
