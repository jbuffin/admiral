package tailscale

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

// The file is empty, so Windows refuses to start it: any error but "not installed" shows it was found.
func TestTailscaleIsFoundInItsProgramFilesFolder(t *testing.T) {
	childenvtest.SplitPath(t)
	programs, _ := childenv.Lookup(childenv.Base(), "ProgramFiles")
	childenvtest.Program(t, filepath.Join(programs, "Tailscale"), "tailscale")
	_, err := run(context.Background(), time.Minute, "version")
	if err == nil || strings.Contains(err.Error(), "not installed") {
		t.Errorf("err = %v; want tailscale found and Windows refusing the empty file", err)
	}
}
