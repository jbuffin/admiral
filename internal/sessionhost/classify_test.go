package sessionhost

import (
	"errors"
	"testing"
)

// Each text is what a tmux client prints when its server is gone: before it connects, or while it waits on the reply.
func TestClassifyTreatsEveryDeadServerMessageAsHostUnavailable(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"no server running on /tmp/x.sock",
		"error connecting to /tmp/x.sock (No such file or directory)",
		"error connecting to /tmp/x.sock (Connection refused)",
		"server exited unexpectedly",
		"server exited",
	} {
		err := &CallError{Command: "display-message", Output: text, Err: errors.New("exit status 1")}
		{
			got := classify(err, true)
			if !errors.Is(got, ErrHostUnavailable) || errors.Is(got, ErrPaneGone) {
				t.Errorf("classify(%q) = %v, want ErrHostUnavailable and not ErrPaneGone", text, got)
			}
		}
		if got := classify(err, false); errors.Is(got, ErrNoSession) != (text != "server exited unexpectedly" && text != "server exited") {
			t.Errorf("a session read on %q = %v", text, got)
		}
	}
	for _, text := range []string{"can't find pane: %9", "no such window: 3"} {
		got := classify(&CallError{Command: "display-message", Output: text, Err: errors.New("exit status 1")}, true)
		if !errors.Is(got, ErrPaneGone) {
			t.Errorf("classify(%q) = %v, want ErrPaneGone", text, got)
		}
	}
}
