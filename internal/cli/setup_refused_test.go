package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestSetupSaysWhyAHarnessCannotBeLaunchedAndPromisesNoLaterLookup(t *testing.T) {
	errs := &bytes.Buffer{}
	s := &session{io: IO{Err: errs}, det: Detection{Refused: map[string]string{"claude": "claude.cmd is a batch file"}}}
	if err := s.mergeDock(config.NewObject(), config.NewObject(), "claude", true); err != nil {
		t.Fatal(err)
	}
	if got := errs.String(); !strings.Contains(got, "claude.cmd is a batch file") || strings.Contains(got, "look it up") {
		t.Errorf("setup said %q", got)
	}
}
