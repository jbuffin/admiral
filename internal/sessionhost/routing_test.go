package sessionhost

import (
	"context"
	"errors"
	"testing"
)

func TestPaneAtSpellsThePaneWithItsSocket(t *testing.T) {
	if got, err := PaneAt("/home/a@b/tmux.sock", "%3"); err != nil || got != "%3@/home/a@b/tmux.sock" {
		t.Errorf("PaneAt = %q, %v", got, err)
	}
	for _, bad := range [][2]string{{"", "%3"}, {"/h/tmux.sock", ""}, {"/h/tmux.sock", "3"}, {"/h/tmux.sock", "%3@/h/tmux.sock"}} {
		if got, err := PaneAt(bad[0], bad[1]); err == nil {
			t.Errorf("PaneAt(%q, %q) = %q, want an error", bad[0], bad[1], got)
		}
	}
}

func TestOpenFromEnvReadsThePaneVariables(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv(SocketEnv, "/home/h/tmux/a.sock")
	t.Setenv(PaneEnv, "%4")
	ops, pane, err := OpenFromEnv()
	if err != nil || ops == nil || pane != "%4@/home/h/tmux/a.sock" {
		t.Fatalf("OpenFromEnv = %v, %q, %v", ops, pane, err)
	}
	// A hook's Ops knows its own server only.
	err = ops.KillPane(context.Background(), "%4@/home/h/tmux/b.sock")
	if err == nil || errors.Is(err, ErrPaneGone) {
		t.Errorf("KillPane on another server = %v, want a refusal", err)
	}
	t.Setenv(PaneEnv, "")
	if _, pane, err := OpenFromEnv(); err == nil {
		t.Errorf("OpenFromEnv with no pane = %q, want an error", pane)
	}
}

func TestServerRefusesAnEncodedPaneID(t *testing.T) {
	// With no tmux to run, only a refusal before the call can give anything but an exec error.
	s := NewServer("/nonexistent/tmux", "/nonexistent/tmux.sock")
	ctx := context.Background()
	const id = "%1@/nonexistent/tmux.sock"
	calls := map[string]func(pane string) error{
		"ReadChatOptions":      func(p string) error { _, err := s.ReadChatOptions(ctx, p); return err },
		"ReadPaneOption":       func(p string) error { _, err := s.ReadPaneOption(ctx, p, "name"); return err },
		"ReadPaneStartCommand": func(p string) error { _, err := s.ReadPaneStartCommand(ctx, p); return err },
		"ReadPanePID":          func(p string) error { _, err := s.ReadPanePID(ctx, p); return err },
		"ReadPaneFacts":        func(p string) error { _, _, _, err := s.ReadPaneFacts(ctx, p); return err },
		"GrowWindow":           func(p string) error { _, err := s.GrowWindow(ctx, p, 100, 30); return err },
		"PasteBuffer":          func(p string) error { return s.PasteBuffer(ctx, p, "buf", false) },
		"PasteMessage":         func(p string) error { return s.PasteMessage(ctx, p, "text") },
		"CapturePane":          func(p string) error { _, err := s.CapturePane(ctx, p); return err },
		"SendLiteral":          func(p string) error { return s.SendLiteral(ctx, p, "text") },
		"SendEnter":            func(p string) error { return s.SendEnter(ctx, p) },
		"SendEscape":           func(p string) error { return s.SendEscape(ctx, p) },
	}
	for name, call := range calls {
		if err := call(id); !errors.Is(err, errEncodedPaneID) {
			t.Errorf("%s(%q) = %v, want the refusal", name, id, err)
		}
		for _, raw := range []string{"%1", "=ship:@5", "=ship:^"} {
			if err := call(raw); errors.Is(err, errEncodedPaneID) {
				t.Errorf("%s(%q) was refused", name, raw)
			}
		}
	}
}
