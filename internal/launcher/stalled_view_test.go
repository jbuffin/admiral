//go:build !windows

package launcher

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

type stalledView struct{ *staleHost }

func (stalledView) AwaitRead(context.Context, string) error {
	return fmt.Errorf("the Station tmux server has stopped answering: %w", sessionhost.ErrNoAnswer)
}

func TestALaunchRefusedByAStalledServerSaysWhich(t *testing.T) {
	t.Parallel()
	l, host, _ := chatRig(t, noSession)
	l.Fleets = stalledView{host}

	err := l.StartChat("work")

	if err == nil || !strings.Contains(err.Error(), "the Station tmux server has stopped answering") {
		t.Errorf("StartChat = %v, want it to name the server that stopped answering", err)
	}
}
