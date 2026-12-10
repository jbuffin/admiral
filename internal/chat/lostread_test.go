package chat

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// lostRead fails the options read as the host does for a pane of a fleet server that is gone and not yet marked lost.
type lostRead struct{ sessionhost.SessionHost }

func (lostRead) ReadOptions(context.Context, sessionhost.Target, []string) (map[string]string, error) {
	return nil, fmt.Errorf("no server running: %w", sessionhost.ErrPaneGone)
}

func TestAFailedOptionsReadKeepsTheChatsOptionsAndTranscript(t *testing.T) {
	t.Parallel()
	svc, fc := hostedChat(t, "claude")
	path := claudeTranscript(t, svc, fc)
	fc.mu.Lock()
	want := fc.st.opts
	fc.st.readAt = time.Time{}
	fc.mu.Unlock()
	svc.Host = lostRead{svc.Host}

	snap, err := fc.refresh(false)
	if err != nil || len(snap.Messages) != 2 {
		t.Errorf("a periodic read that fails answers %d messages, %v, want the 2 already read", len(snap.Messages), err)
	}
	fc.mu.Lock()
	opts, followed := fc.st.opts, fc.st.path
	fc.mu.Unlock()
	if opts != want || followed != path {
		t.Errorf("after the failed read the options are %+v following %q, want %+v following %q", opts, followed, want, path)
	}
	if _, _, status, msg := fc.readyState(); status != http.StatusBadGateway {
		t.Errorf("readyState on a read that fails = %d %q, want 502", status, msg)
	}
}
