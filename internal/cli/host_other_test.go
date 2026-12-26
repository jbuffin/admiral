//go:build !windows

package cli

import (
	"strings"
	"testing"
)

func TestHostRefusesWhereTmuxKeepsTheSessions(t *testing.T) {
	if err := Host(nil, "v", IO{}); err == nil || !strings.Contains(err.Error(), "only on Windows") {
		t.Errorf("Host = %v", err)
	}
}
