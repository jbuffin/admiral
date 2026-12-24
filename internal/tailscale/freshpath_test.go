package tailscale

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTailscaleIsLookedUpOnTheBaseEnvironmentsPath(t *testing.T) {
	testexe.NeedPOSIXShell(t)
	fresh, own := childenvtest.SplitPath(t)
	testexe.Write(t, filepath.Join(own, "tailscale"), "#!/bin/sh\necho own\n")

	if out, err := run(context.Background(), time.Minute, "version"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("on the server's own PATH only: %q, %v; want not installed", out, err)
	}
	testexe.Write(t, filepath.Join(fresh, "tailscale"), "#!/bin/sh\necho fresh\n")
	out, err := run(context.Background(), time.Minute, "version")
	if err != nil || strings.TrimSpace(string(out)) != "fresh" {
		t.Errorf("run = %q, %v; want the one on the base PATH", out, err)
	}
}
