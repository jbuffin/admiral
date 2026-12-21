package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Panes cannot kill Admiral's tmux server: the pane process reaches only its own private server.

// serverAnswers is whether both the station's server and the work fleet's, which holds these ships, answer.
func (w *world) serverAnswers() bool {
	// Each is asked by name: w.tmux("list-sessions") succeeds while any one server answers.
	for _, sock := range []string{w.sock(), w.fleetSock("work")} {
		if _, err := w.tmuxAt(sock, "list-sessions"); err != nil {
			return false
		}
	}
	return true
}

// otherServer starts a tmux server under its own TMUX_TMPDIR, as a user's own tmux would be.
func (w *world) otherServer(name string) (dir, sock string) {
	w.t.Helper()
	dir = filepath.Join(w.root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatal(err)
	}
	sock = filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), "default")
	w.t.Cleanup(func() { killTmux(sock) })
	cmd := exec.Command("tmux", "new-session", "-d", "-s", "mine", "sleep 300")
	cmd.Env = append(w.baseEnv(), "TMUX_TMPDIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("starting the other tmux server in %s: %v\n%s", dir, err, out)
	}
	return dir, sock
}

// waitCommandEnded waits for the ship's `sh` cue to finish, or for Admiral's server to stop answering (a killed server takes the pane with it).
func (w *world) waitCommandEnded(session string) {
	w.t.Helper()
	until(w.t, "the pane's command to end or Admiral's tmux server to stop answering", func() bool {
		_, err := os.Stat(filepath.Join(w.rec, session, "sh-done"))
		return err == nil || !w.serverAnswers()
	})
}

func serverUp(sock string) bool {
	return exec.Command("tmux", "-S", sock, "list-sessions").Run() == nil
}

func TestShipPaneCannotKillAdmiralsTmuxServer(t *testing.T) {
	t.Parallel()

	t.Run("a bare kill-server", func(t *testing.T) {
		w := newWorld(t)
		w.writeCue("sh tmux kill-server", "wait go", "hook needs_you")
		w.start()
		ship := w.launch(w.order("work", "claude", "killer", commodore, "x"))
		w.waitCommandEnded(ship.Session)

		holdThat(t, "Admiral's tmux server answers after a ship's pane ran a bare `tmux kill-server`", w.serverAnswers)
		holdThat(t, "the ship's tmux session is still there", func() bool {
			s := w.sessions()
			return len(s) == 1 && s[0] == ship.Session
		})

		w.touch(ship.Session, "go")
		w.waitFile(ship.Session, "cues-done")
		w.in.waitShipsList(t, "the ship to need you after a hook ran, as Admiral reports it", func(l []shipJSON) bool {
			return byName(l)[ship.Name].Status == "standing_by"
		})
	})

	t.Run("a kill-server aimed through TMUX_TMPDIR", func(t *testing.T) {
		w := newWorld(t)
		dir, other := w.otherServer("o")
		w.writeCue("sh TMUX_TMPDIR="+dir+" tmux kill-server", "wait go", "hook needs_you")
		w.start()
		ship := w.launch(w.order("work", "claude", "aimer", commodore, "x"))
		w.waitCommandEnded(ship.Session)

		holdThat(t, "Admiral's tmux server answers after a ship's pane ran `TMUX_TMPDIR=<dir> tmux kill-server`", w.serverAnswers)
		holdThat(t, "the ship's tmux session is still there", func() bool {
			s := w.sessions()
			return len(s) == 1 && s[0] == ship.Session
		})
		until(t, "the server under the named TMUX_TMPDIR to be gone: the pane may reach that one", func() bool { return !serverUp(other) })

		w.touch(ship.Session, "go")
		w.waitFile(ship.Session, "cues-done")
		w.in.waitShipsList(t, "the ship to need you after a hook ran, as Admiral reports it", func(l []shipJSON) bool {
			return byName(l)[ship.Name].Status == "standing_by"
		})
	})
}

func TestCrewBoatPaneCannotKillAdmiralsTmuxServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.proveGuard()
	w.writeCue("hook working")
	w.start()
	ship := w.launch(w.order("work", "claude", "alpha", noSkill, "go"))
	w.waitFile(ship.Session, "cues-done")
	sess := ship.Session
	dir := filepath.Join(w.root, "anywhere")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// The boat reads the cue file as it starts; the ship has finished its own.
	w.writeCue("sh tmux kill-server")
	r := crewCall(w, sess, "", "launch", "--name", "killer", "--dir", dir, "--", "do it")
	w.expectExit(r, 0, "crew launch killer")
	boat := sess + "/crew/killer"
	w.waitCommandEnded(boat)

	holdThat(t, "Admiral's tmux server answers after a crew boat's pane ran a bare `tmux kill-server`", w.serverAnswers)
	holdThat(t, "the ship's tmux session is still there", func() bool {
		for _, s := range w.sessions() {
			if s == sess {
				return true
			}
		}
		return false
	})
	holdThat(t, "the boat's window is still there and alive", func() bool {
		for _, p := range w.crewPanes(sess) {
			if p.crew == "killer" {
				return p.dead == "0"
			}
		}
		return false
	})
}
