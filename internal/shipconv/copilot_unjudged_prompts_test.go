package shipconv

import (
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
)

func TestADenyWithTwoPromptsOnAServerNobodyCanJudgeEndsTheTurn(t *testing.T) {
	f := newFixture(t)
	f.svc.owns = ownedBy(proctree.OwnerUnknown)
	path := f.seedCopilot()
	appendTo(t, path, toolStartLine("ev-1", "tc-1"))
	srv := newFakeUIServer(t)
	f.uiServerShip("pilot", path, srv.port())
	sub := dial(t, serve(t, f))
	sub.send("conversation_open", "pilot")
	peer, ok := srv.accepted(5 * time.Second)
	if !ok {
		t.Fatal("the ship's --ui-server was never dialed to be read")
	}
	peer.attach()
	peer.recoverWith(nil)
	sub.opened("pilot")
	peer.permissionEvent("permission.requested", "req-1", "tc-1")
	peer.permissionEvent("permission.requested", "req-2", "tc-2")
	peer.settle(sub, "asked")

	e := endpointPane(t, f)
	if got := e.reply(e.postFor("deny", "", "")); got.body["sent"] != "keys" {
		t.Fatalf("reply = %d %v, want the answer sent as keys", got.code, got.body)
	}
	if state, reason := e.option("state"), e.option("reason"); state != "needs_you" || reason != "stop" {
		t.Errorf("pane = %s %s, want a finished turn", state, reason)
	}
}
