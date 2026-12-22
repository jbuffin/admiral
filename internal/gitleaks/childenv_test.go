package gitleaks

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestGitleaksLosesAnOutsideConfigWhateverItsCaseOnWindows(t *testing.T) {
	childenvtest.Scrubs(t, scrubbed, "GITLEAKS_CONFIG", "GITLEAKS_CONFIG_TOML")
}
