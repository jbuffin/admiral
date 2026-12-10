package ships

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
)

// fakeClaudeImages makes the rig's ship pane draw "[Image #1]" each time it reads Ctrl-V, as Claude Code does with an image on the clipboard.
func fakeClaudeImages(t *testing.T, r *stuckRig) {
	t.Helper()
	script := `stty raw -echo; while :; do c=$(dd bs=1 count=1 2>/dev/null | od -An -c | tr -d ' '); [ "$c" = "026" ] && printf '[Image #1] '; done`
	if out, err := exec.Command(r.tmux, "-S", r.sock, "respawn-pane", "-k", "-t", "=stuck:0", "sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("respawn-pane: %v\n%s", err, out)
	}
	r.s.Launcher = &launcher.Launcher{Tmux: r.tmux, Socket: r.sock}
	r.freshLaunch(t, "=stuck:", "-t")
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

func TestPasteImagePressesCtrlVAndAnswersOnceThePaneShowsTheImage(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r)

	for i := range 2 {
		if w := r.pasteImage(true, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pasted":true`) {
			t.Fatalf("paste %d from this Mac: %d %s, want 200 pasted", i+1, w.Code, w.Body)
		}
	}
}

func TestPasteImageIsRefusedFromAnotherDeviceAndForAnotherHarness(t *testing.T) {
	t.Parallel()
	r := newStuckRig(t)
	fakeClaudeImages(t, r)

	if w := r.pasteImage(false, ""); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "clipboard") {
		t.Errorf("paste from another device: %d %s, want 403 about the Mac's clipboard", w.Code, w.Body)
	}
	if out, err := exec.Command(r.tmux, "-S", r.sock, "set-option", "-w", "-t", "=stuck:mate", "@admiral-harness", "codex").CombinedOutput(); err != nil {
		t.Fatalf("set-option: %v\n%s", err, out)
	}
	r.freshLaunch(t, "=stuck:mate", "-w", "-t")
	if w := r.pasteImage(true, "mate"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Terminal tab") {
		t.Errorf("paste into a Codex boat: %d %s, want 409 pointing at the Terminal tab", w.Code, w.Body)
	}
}
