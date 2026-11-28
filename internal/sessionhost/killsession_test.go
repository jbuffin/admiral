package sessionhost

import (
	"context"
	"testing"
)

func TestKillSessionCountsASessionThatIsAlreadyGoneAsDone(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	tmp, sock := tmuxRig(t, tmux)
	s := NewServer(tmux, sock)
	ctx := context.Background()

	if err := s.KillSession(ctx, "ghost"); err != nil {
		t.Fatalf("no server running: %v, want nil", err)
	}
	for _, name := range []string{"keep", "gone"} {
		if err := s.StartSession(SessionSpec{Name: name, Dir: tmp, Argv: []string{"sleep", "60"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.KillSession(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := s.KillSession(ctx, "gone"); err != nil {
		t.Fatalf("a session already killed: %v, want nil", err)
	}
	if !s.HasSession(ctx, "keep") {
		t.Fatal("killing a gone session must leave the others running")
	}
}
