package probes_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/probes"
)

func TestTheSandboxWarningNamesWhicheverOfBwrapAndSocatIsMissingOnLinux(t *testing.T) {
	for _, c := range []struct {
		name, goos string
		onPath     []string
		wants      []string
		notWants   []string
	}{
		{"linux with neither", "linux", nil, []string{"bwrap", "socat", "apt install bubblewrap socat", "dnf install bubblewrap socat", "pacman -S bubblewrap socat"}, nil},
		{"linux without socat", "linux", []string{"bwrap"}, []string{"socat", "apt install socat"}, []string{"bubblewrap"}},
		{"linux without bwrap", "linux", []string{"socat"}, []string{"bwrap", "apt install bubblewrap"}, []string{"socat"}},
		{"linux with both", "linux", []string{"bwrap", "socat"}, nil, nil},
		{"a Mac with neither", "darwin", nil, nil, nil},
	} {
		restore := probes.SetSandboxHost(c.goos, c.onPath...)
		got := probes.BubblewrapWarning()
		restore()
		if (got != "") != (c.wants != nil) {
			t.Errorf("%s: warning = %q, want a warning %v", c.name, got, c.wants != nil)
		}
		for _, w := range c.wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s: warning = %q, want %q", c.name, got, w)
			}
		}
		for _, w := range c.notWants {
			if strings.Contains(got, w) {
				t.Errorf("%s: warning = %q, should not mention %q", c.name, got, w)
			}
		}
	}
}
