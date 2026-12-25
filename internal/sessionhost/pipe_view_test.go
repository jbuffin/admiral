// What a join does with the frames a newer host may send, against a scripted host.
package sessionhost

import (
	"net"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// joined is a view of a scripted host, which sends what after its reply to the join.
func joined(t *testing.T, what func(host net.Conn)) View {
	t.Helper()
	conn := scripted(t, func(host net.Conn) {
		request, err := greet(host)
		if err == nil && writeMsg(host, wireMsg{"id": request["id"]}) == nil {
			what(host)
		}
	})
	v, err := boundedHost(t, nil, conn).Join(t.Context(), "%1")
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	t.Cleanup(v.Leave)
	return v
}

func unknownFrame(host net.Conn) { _ = pipeproto.WriteFrame(host, 'Z', []byte("from a newer host")) }

func screen(host net.Conn) {
	_ = writeMsg(host, wireMsg{"event": pipeproto.EventScreen, "screen": "shown", "cols": 80, "rows": 24})
}

func TestAJoinSkipsAnUnknownFrameBeforeTheScreen(t *testing.T) {
	v := joined(t, func(host net.Conn) {
		unknownFrame(host)
		screen(host)
	})
	if got := v.Snapshot().Screen; got != "shown" {
		t.Errorf("the screen is %q, want shown", got)
	}
}

func TestAPipeViewSaysItsHostAnswersQueries(t *testing.T) {
	if !joined(t, screen).Snapshot().AnswersQueries {
		t.Error("the snapshot does not say the host answers queries")
	}
}

func TestAnOpenViewSkipsAnUnknownFrame(t *testing.T) {
	v := joined(t, func(host net.Conn) {
		screen(host)
		unknownFrame(host)
		_ = pipeproto.WriteOutput(host, pipeproto.JoinStream, []byte("still here"))
	})
	select {
	case got, open := <-v.Output():
		if !open || string(got) != "still here" {
			t.Errorf("the output gave %q, open %v, want still here", got, open)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the view gave no output")
	}
}
