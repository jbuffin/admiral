package launcher

import "testing"

func TestOnIsACopyOnAnotherSocketAndLeavesTheOriginal(t *testing.T) {
	t.Parallel()
	l := &Launcher{Tmux: "tmux", Socket: "/home/tmux.sock", Home: "/home", Port: "7777"}

	on := l.On("/home/tmux/work.sock")

	if on == l {
		t.Fatal("On returned the launcher itself: a ship's socket must not change the station launcher")
	}
	if on.Socket != "/home/tmux/work.sock" || l.Socket != "/home/tmux.sock" {
		t.Errorf("sockets = %q (copy) and %q (original), want the ship's and the station's", on.Socket, l.Socket)
	}
	if on.Tmux != l.Tmux || on.Home != l.Home || on.Port != l.Port {
		t.Errorf("the copy lost the launcher's own settings: %+v", on)
	}
}
