package shipconv

import (
	"io"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/ships"
)

func TestAPermissionStopHoldsTheConnectionOfAnUnwatchedShipUntilNoPromptIsOpen(t *testing.T) {
	r := newRuledShip(t)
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
	peer := r.dialed(t)
	peer.asks("req-1", nil, "go test")
	eventually(t, "the prompt to be read", func() bool { return r.f.svc.PermissionOpen("pilot", "") })

	// The hook's or a keystroke's working write.
	r.f.mu.Lock()
	stopped = false
	r.f.mu.Unlock()
	for range 3 {
		received(t, listed, "a reconcile")
	}
	if !r.f.svc.PermissionOpen("pilot", "") {
		t.Fatal("the connection was released with a prompt still open")
	}

	peer.permissionEvent("permission.completed", "req-1", callOf("req-1"))
	peer.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, peer.br); err != nil {
		t.Errorf("the connection was not released once no prompt was open: %v", err)
	}
}
