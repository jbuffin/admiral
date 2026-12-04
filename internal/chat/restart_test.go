package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func postRestart(r *turnRig) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	r.svc.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/chat/work/restart", nil))
	return rec
}

func (r *turnRig) pane() string {
	sess, _ := r.fc.session()
	return sess.PaneID
}

func TestRestartReplacesASessionNewChatWouldOnlyClear(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	if f, _ := r.svc.Config().Fleet("work"); !r.fc.clears(f) {
		t.Fatal("the session does not match the fleet's settings, so this proves nothing")
	}
	before := r.pane()
	if rec := postRestart(r); rec.Code != http.StatusOK {
		t.Fatalf("restart = %d %s, want 200", rec.Code, rec.Body)
	}
	r.tickUntil("a new chat session", func() bool { p := r.pane(); return p != "" && p != before && !r.fc.restarting.Load() })
}

func TestRestartWithAnItemQueuedRestartsOnlyAfterTheQueueDrained(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	before := r.pane()
	r.enqueue("a", "REPORT-A")
	rec := postRestart(r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deferred":true`) {
		t.Fatalf("restart = %d %s, want 200 and deferred", rec.Code, rec.Body)
	}
	replaced := func() bool { return r.pane() != before }
	r.holdOn(nil, "the session was replaced with a report queued", replaced)
	r.tickUntil("REPORT-A typed", r.typedOnce("REPORT-A"))
	r.promptStarts()
	r.hold("the session was replaced while the report turn ran", replaced)
	r.turnEnds()
	r.tickUntil("the deferred restart", func() bool { p := r.pane(); return p != "" && p != before })
}

func TestANewChatAfterADeferredRestartDoesNotTurnItIntoAClear(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	before := r.pane()
	r.enqueue("a", "REPORT-A")
	postRestart(r)
	if code, _ := r.newChat(); code != http.StatusOK {
		t.Fatalf("New chat = %d, want 200", code)
	}
	r.tickUntil("REPORT-A typed", r.typedOnce("REPORT-A"))
	r.promptStarts()
	r.turnEnds()
	r.tickUntil("the deferred restart", func() bool { p := r.pane(); return p != "" && p != before })
}

func TestADeferredRestartSurvivesTheEngineersMessageAndWaitsForItsTurn(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	before := r.pane()
	r.enqueue("a", "REPORT-A")
	postRestart(r)
	r.tickUntil("REPORT-A typed", r.typedOnce("REPORT-A"))
	r.promptStarts()
	if err := r.fc.send("ENGINEER-HELLO"); err != nil {
		t.Fatalf("send: %v", err)
	}
	r.turnEnds()
	replaced := func() bool { return r.pane() != before }
	r.hold("the session was replaced before the message's turn started", replaced)
	r.promptStarts()
	r.turnEnds()
	r.tickUntil("the deferred restart", func() bool { p := r.pane(); return p != "" && p != before })
}

func TestRestartRefusesAChatThatIsNotRunning(t *testing.T) {
	t.Parallel()
	r := newTurnRig(t, "claude")
	if out, err := exec.Command(r.svc.Tmux, "-S", r.svc.Socket, "kill-session", "-t", "="+sessionhost.ChatSession("work")).CombinedOutput(); err != nil {
		t.Fatalf("kill-session: %v: %s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.svc.Host.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	rec := postRestart(r)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the chat is not running") {
		t.Errorf("restart = %d %s, want 409 saying the chat is not running", rec.Code, rec.Body)
	}
	if _, running := r.fc.session(); running {
		t.Error("restart started a chat that was stopped")
	}
}
