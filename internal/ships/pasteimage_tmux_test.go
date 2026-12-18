package ships

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeClaudeImages makes the rig's ship pane a Claude Code pane that draws its input box once its tty is raw, and on each Ctrl-V adds
// one "[Image #N]" to the box when attach is set, as Claude Code does with an image on the clipboard, or else one to the transcript above it.
func fakeClaudeImages(t *testing.T, r *stuckRig, attach bool) {
	t.Helper()
	grow := "t=$((t+1))"
	if attach {
		grow = "n=$((n+1))"
	}
	script := `stty raw -echo; n=0; t=0
draw() { printf '\033[H\033[2J'; i=0; while [ $i -lt $t ]; do printf 'Read [Image #9]\r\n'; i=$((i+1)); done
  printf '──────────\r\n> '; i=0; while [ $i -lt $n ]; do i=$((i+1)); printf '[Image #%d] ' $i; done; printf '\r\n──────────\r\n'; }
draw; while :; do c=$(dd bs=1 count=1 2>/dev/null | od -An -c | tr -d ' '); [ "$c" = "026" ] && { ` + grow + `; draw; }; done`
	if out, err := exec.Command(r.tmux, "-S", r.sock, "respawn-pane", "-k", "-t", "=stuck:0", "sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("respawn-pane: %v\n%s", err, out)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-t", "=stuck:", "@admiral-harness", "claude").CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v\n%s", err, out)
	}
	r.freshLaunch(t, "=stuck:", "-t")
	// The box is drawn after stty: a Ctrl-V before raw mode would be the tty's literal-next and never reach the script.
	waitUntil(t, "the fake's input box", func() bool {
		out, _ := exec.Command(r.tmux, "-S", r.sock, "capture-pane", "-p", "-t", "=stuck:0").Output()
		return strings.Count(string(out), "──────────") == 2
	})
}

// freshLaunch stamps a pane launched just now, so it is not yet waiting on its first hook.
func (r *stuckRig) freshLaunch(t *testing.T, target string, flags ...string) {
	t.Helper()
	args := append([]string{"-S", r.sock, "set-option"}, flags...)
	args = append(args, target, "@admiral-launched", time.Now().UTC().Format(time.RFC3339))
	if out, err := exec.Command(r.tmux, args...).CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v\n%s", err, out)
	}
	if err := r.s.Host.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (r *stuckRig) pasteImage(local bool, boat string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	if local {
		req.RemoteAddr, req.Host = "127.0.0.1:5000", "localhost:8080"
	}
	req.SetPathValue("session", "stuck")
	if boat != "" {
		req.SetPathValue("name", boat)
	}
	w := httptest.NewRecorder()
	r.s.servePasteImage(w, req)
	return w
}

func TestPasteImagePressesCtrlVAndAnswersOnceTheInputShowsTheImage(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r, true)

	for i := 1; i <= 2; i++ {
		want := `"images":` + strconv.Itoa(i)
		if w := r.pasteImage(true, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("paste %d from this computer: %d %s, want 200 with %s", i, w.Code, w.Body, want)
		}
	}
}

func TestPasteImageAnswers502WhenOnlyTheTranscriptShowsAnImage(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r, false)

	if w := r.pasteImage(true, ""); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "did not show an image") {
		t.Errorf("paste with an image only in the transcript: %d %s, want 502 did not show an image", w.Code, w.Body)
	}
}

func TestPasteImageIsRefusedWhileThePaneWaitsOnAnAnswer(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r, true)
	for _, reason := range []string{"question", "permission:Bash", "permission", "notification:permission_prompt", "notification:elicitation_dialog"} {
		for _, opt := range [][]string{{"@admiral-state", "needs_you"}, {"@admiral-reason", reason}} {
			if out, err := exec.Command(r.tmux, append([]string{"-S", r.sock, "set-option", "-p", "-t", "=stuck:0"}, opt...)...).CombinedOutput(); err != nil {
				t.Fatalf("set-option: %v\n%s", err, out)
			}
		}
		r.freshLaunch(t, "=stuck:", "-t")
		if w := r.pasteImage(true, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "waiting on an answer") {
			t.Errorf("paste while the pane needs you for %s: %d %s, want 409 saying it waits on an answer", reason, w.Code, w.Body)
		}
	}
}

func TestPasteImageIsRefusedFromAnotherDeviceAndForAnotherHarness(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r, true)

	if w := r.pasteImage(false, ""); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "localhost") {
		t.Errorf("paste from another device: %d %s, want 403 saying to open Admiral at localhost", w.Code, w.Body)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-w", "-t", "=stuck:mate", "@admiral-harness", "codex").CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v\n%s", err, out)
	}
	r.freshLaunch(t, "=stuck:mate", "-w", "-t")
	if w := r.pasteImage(true, "mate"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "does not run Claude Code") {
		t.Errorf("paste into a Codex boat: %d %s, want 409 saying it does not run Claude Code", w.Code, w.Body)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-u", "-t", "=stuck:", "@admiral-harness").CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v\n%s", err, out)
	}
	r.freshLaunch(t, "=stuck:", "-t")
	if w := r.pasteImage(true, ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "does not run Claude Code") {
		t.Errorf("paste into a ship with no harness: %d %s, want 409 saying it does not run Claude Code", w.Code, w.Body)
	}
}
