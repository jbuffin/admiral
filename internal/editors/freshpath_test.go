package editors

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestCodeIsLookedUpOnTheBaseEnvironmentsPath(t *testing.T) {
	fresh, own := childenvtest.SplitPath(t)
	childenvtest.Program(t, own, "code")
	want := childenvtest.Program(t, fresh, "code")
	if got, err := realDetector().lookPath("code"); err != nil || !strings.EqualFold(got, want) {
		t.Errorf("lookPath = %q, %v; want %s", got, err, want)
	}
}
