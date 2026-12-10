package chat

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// stampView is the station's host seen as a Fleet member: its rows carry the member's socket.
type stampView struct {
	sessionhost.SessionHost
	sock string
}

func (v stampView) Snapshot() ([]sessionhost.Session, map[string]bool) {
	rows, lost := v.SessionHost.Snapshot()
	for i := range rows {
		rows[i].Socket = v.sock
	}
	return rows, lost
}

// onMember makes the rig's chat server a member: the service's own station socket holds nothing, so only a write
// routed by the chat's row socket reaches the pane.
func (r *turnRig) onMember() (memberSock string) {
	r.t.Helper()
	memberSock = r.svc.Socket
	// A server of the host that was never started, so a read of it finds no session.
	r.svc.Socket = filepath.Join(filepath.Dir(memberSock), "tmux", "station.sock")
	r.svc.Host = stampView{SessionHost: r.svc.Host, sock: memberSock}
	return memberSock
}

func (r *turnRig) memberScreen(sock string) string {
	r.t.Helper()
	sess, _ := r.fc.session()
	out, err := exec.Command(r.svc.Tmux, "-S", sock, "capture-pane", "-p", "-J", "-t", sessionhost.TmuxPane(sess.PaneID)).CombinedOutput()
	if err != nil {
		r.t.Fatalf("capture-pane: %v: %s", err, out)
	}
	return string(out)
}

func TestSendPastesIntoAChatOnAMembersServer(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	sock := r.onMember()

	if err := r.svc.Send("work", "MEMBER-HELLO"); err != nil {
		t.Fatalf("Send to a chat on a member's server: %v", err)
	}

	if got := strings.Count(r.memberScreen(sock), "MEMBER-HELLO"); got != 1 {
		t.Errorf("the pane on the member's server shows the message %d times, want once", got)
	}
}

func TestInterruptPressesEscapeOnAChatOnAMembersServer(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	k := r.recordTmux()
	r.setState("working", "")
	sock := r.onMember()

	interrupted(t, r.interrupt(), 200, true)

	calls := k.changes()
	if len(calls) != 1 || !strings.Contains(calls[0], "-S "+sock+" ") || !strings.Contains(calls[0], "send-keys") {
		t.Errorf("pane changes = %q, want one Escape sent with -S %s", calls, sock)
	}
}

func TestANewChatEndsTheOldSessionOnTheMembersServer(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	k := r.recordTmux()
	sock := r.onMember()

	r.fc.op.Lock()
	_, lerr := r.fc.newChatLocked(false, true)
	r.fc.op.Unlock()

	if lerr != nil {
		t.Fatalf("a restart of a chat on a member's server: %s", lerr.Msg)
	}
	var killed bool
	for _, c := range k.changes() {
		if strings.Contains(c, "kill-session") {
			killed = true
			if !strings.Contains(c, "-S "+sock+" ") {
				t.Errorf("the old session was ended with %q, want -S %s", c, sock)
			}
		}
	}
	if !killed {
		t.Error("no kill-session was sent for the old chat session")
	}
}
