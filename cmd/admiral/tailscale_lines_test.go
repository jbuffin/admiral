package main

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/tailscale"
)

// A funneled TCP forward fails the serve check first, which must not hide that Admiral is public.
func TestTailscaleLinesNameFunnelOverAnEarlierFailedCheck(t *testing.T) {
	got := tailscaleLines(tailscale.Report{Funnel: true, Checks: []tailscale.Check{
		{ID: tailscale.CheckServe, Detail: "raw TCP forward"},
		{ID: tailscale.CheckFunnel, Detail: "Funnel is on"},
	}}, "")
	if !strings.Contains(got, "Funnel is on") {
		t.Errorf("lines = %q, want the Funnel check", got)
	}
}
