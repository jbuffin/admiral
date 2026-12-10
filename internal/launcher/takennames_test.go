package launcher

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// takenRig is a launcher whose host snapshot leaves out a session tmux still lists, as it does one with only crew panes left.
func takenRig(t *testing.T, session string, snapshot func() ([]sessionhost.Session, error)) *Launcher {
	t.Helper()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is required:", err)
	}
	dir, err := os.MkdirTemp("/tmp", "adm") // a socket path under the test's own temp dir is too long
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "t.sock")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	l := &Launcher{Tmux: tmux, Socket: sock, Ops: sessionhost.OpenAt(tmux, sock), Home: t.TempDir(), Sessions: snapshot}
	if _, err := l.Ops.StartSession(context.Background(), sessionhost.SessionSpec{Name: session, Dir: t.TempDir(), Argv: []string{"sleep", "300"}}); err != nil {
		t.Fatal(err)
	}
	return l
}

func noSessions() ([]sessionhost.Session, error) { return nil, nil }

func TestASessionTheSnapshotLeavesOutIsStillLive(t *testing.T) {
	l := takenRig(t, "kelpie", noSessions)

	_, _, err := l.nameFor(Request{Session: "kelpie", Name: "Kelpie"}, "")

	var refused *Error
	if !errors.As(err, &refused) || refused.Status != http.StatusConflict || !strings.Contains(refused.Msg, "ship kelpie is already live") {
		t.Errorf("err = %v, want 409 ship kelpie is already live", err)
	}
}

func TestPickingANameSkipsASessionTheSnapshotLeavesOut(t *testing.T) {
	hidden, free := names[3], names[7]
	l := takenRig(t, Slug(hidden), noSessions)
	held := map[string]bool{}
	for _, n := range names {
		held[Slug(n)] = n != hidden && n != free
	}
	l.Elsewhere = func() map[string]bool { return held }

	for range 20 {
		got, err := l.pickNameIn("")
		if err != nil {
			t.Fatal(err)
		}
		if got != free {
			t.Fatalf("picked %q, want %q: %q is a live session", got, free, hidden)
		}
	}
}

func TestOnlyAHostNotConnectedYetIsPassedOverWhenNaming(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.sock")
	for _, c := range []struct {
		what    string
		err     error
		refused bool
	}{
		{"not connected", sessionhost.ErrHostUnavailable, false},
		{"another failure", errors.New("boom"), true},
	} {
		l := &Launcher{Tmux: "tmux", Socket: missing, Home: t.TempDir(), Sessions: func() ([]sessionhost.Session, error) { return nil, c.err }}
		_, _, err := l.nameFor(Request{Session: "kelpie", Name: "Kelpie"}, "")
		var e *Error
		if got := errors.As(err, &e) && e.Status == http.StatusInternalServerError; got != c.refused || (!c.refused && err != nil) {
			t.Errorf("%s: err = %v, want a 500 refusal: %v", c.what, err, c.refused)
		}
	}
}
