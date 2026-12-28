package shipconv

import (
	"io"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

func TestAPermissionStopHoldsTheConnectionOfAnUnwatchedShipUntilNoPromptIsOpen(t *testing.T) {
	r, peer, unstop := stoppedRuledShip(t, 0)

	unstop()

	if !r.f.svc.PermissionOpen("pilot", "") {
		t.Fatal("the connection was released with a prompt still open")
	}

	peer.permissionEvent("permission.completed", "req-1", callOf("req-1"))
	peer.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, peer.br); err != nil {
		t.Errorf("the connection was not released once no prompt was open: %v", err)
	}
}

// stoppedRuledShip is a ruled ship stopped on one prompt; unstop is the hook's or a keystroke's working write,
// after which three reconcile passes have run.
func stoppedRuledShip(t *testing.T, hold time.Duration) (r *ruledShip, peer *wirePeer, unstop func()) {
	t.Helper()
	r = newRuledShip(t)
	r.f.svc.stopHold = hold
	stopped, listed := true, make(chan struct{}) // stopped is guarded by f.mu
	list := r.f.svc.liveShips
	r.f.svc.liveShips = func() []ships.Ship {
		out := list()
		r.f.mu.Lock()
		if stopped {
			out[0].Status, out[0].Reason = ships.StatusNeedsYou, permissionStopReason
		}
		r.f.mu.Unlock()
		select {
		case listed <- struct{}{}:
		default:
		}
		return out
	}
	r.start(t)
	peer = r.dialed(t)
	peer.asks("req-1", nil, "go test")
	eventually(t, "the prompt to be read", func() bool { return r.f.svc.PermissionOpen("pilot", "") })
	return r, peer, func() {
		r.f.mu.Lock()
		stopped = false
		r.f.mu.Unlock()
		// Each pass lists three times, this one last: ten receives outlast three whole passes.
		for range 10 {
			select {
			case <-listed:
			case <-time.After(10 * time.Second):
				t.Fatal("within 10s: no reconcile")
			}
		}
	}
}

func TestADroppedConnectionIsKeptForAStopUntilItsPromptsAreReadAgain(t *testing.T) {
	r, peer, unstop := stoppedRuledShip(t, time.Minute)
	peer.c.Close()
	eventually(t, "the drop to be read", func() bool { return !r.f.svc.PermissionOpen("pilot", "") })

	unstop()

	next, ok := r.srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("the connection was given up before it was dialed again")
	}
	next.attach()
	next.recoverWith([]map[string]any{{"requestId": "req-1", "request": map[string]any{"kind": "commands", "toolCallId": callOf("req-1")}}})
	eventually(t, "the prompt to be read again", func() bool { return r.f.svc.PermissionOpen("pilot", "") })
}

func TestAServerThatIsGoneIsNotHeldForAStopForever(t *testing.T) {
	r, peer, unstop := stoppedRuledShip(t, time.Nanosecond)
	r.srv.ln.Close()
	peer.c.Close()
	eventually(t, "the drop to be read", func() bool { return !r.f.svc.PermissionOpen("pilot", "") })

	unstop()

	if r.f.svc.readerOf(key("pilot", "")) != nil {
		t.Error("the connection to a server that is gone is still held")
	}
}
