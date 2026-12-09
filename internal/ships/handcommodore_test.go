package ships

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removeCommodore deletes the loose Commodore the rig's claude dock starts with.
func (r *handRig) removeCommodore(t *testing.T) {
	t.Helper()
	dir := r.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"]
	if err := os.RemoveAll(filepath.Join(dir, "skills", "commodore")); err != nil {
		t.Fatal(err)
	}
}

func TestAShipOnADockWithoutCommodoreSaysSoAsItsHandRefusal(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	if v, ok := r.saltpaw(t)["hand_refusal"]; ok {
		t.Fatalf("hand_refusal = %v while the dock has Commodore, want none", v)
	}
	r.removeCommodore(t)
	got, _ := r.saltpaw(t)["hand_refusal"].(string)
	if !strings.Contains(got, "Commodore") {
		t.Errorf("hand_refusal = %q, want it to name Commodore", got)
	}
}

func TestHandToCommodoreIsRefusedAndTheShipStaysLiveWhenTheDockHasNoCommodore(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.turn(t, "needs_you", "stop")
	r.removeCommodore(t)
	msg := r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict)
	if !strings.Contains(msg, "Commodore") {
		t.Errorf("refusal = %q, want it to name Commodore", msg)
	}
	if !r.afloat() {
		t.Error("the ship was stopped by a refused hand")
	}
}

func TestAProjectCopyOfCommodoreIsNotRefused(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.removeCommodore(t)
	writeRef(t, filepath.Join(r.checkout, ".claude", "skills", "commodore", "SKILL.md"), "---\nname: commodore\n---\n")
	if v, ok := r.saltpaw(t)["hand_refusal"]; ok {
		t.Errorf("hand_refusal = %v with a project copy, want none", v)
	}
	r.turn(t, "working", "")
	if rec := r.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
		t.Errorf("hand with a project copy = %d %s, want 202", rec.Code, rec.Body)
	}
}

func TestACommodoreThatGoesAwayDuringAHandFailsTheHandAndLeavesTheShipLive(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	ref := r.queue(t, `{"kind":"issue"}`)
	writeRef(t, ref, "https://github.com/acme/widgets/issues/9\n")
	r.removeCommodore(t)
	r.endTurn(t)

	waitUntil(t, "the handing_failed record", func() bool { return len(outcomeLines(t, r.home, "saltpaw", "handing_failed")) > 0 })
	got := outcomeLines(t, r.home, "saltpaw", "handing_failed")
	if len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]["reason"]), "Commodore") {
		t.Errorf("handing_failed records = %v, want one whose reason names Commodore", got)
	}
	if !r.afloat() {
		t.Fatal("the ship was stopped for a relaunch that could not happen")
	}
	if got := outcomeLines(t, r.home, "saltpaw", "stopped"); len(got) != 0 {
		t.Errorf("stopped records = %v, want none", got)
	}
	if _, err := os.Stat(filepath.Join(r.rec, "argv-2")); err == nil {
		t.Error("the relaunch went ahead")
	}
}

func TestADockRemovedDuringAHandFailsTheHandAndLeavesTheShipLive(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	ref := r.queue(t, `{"kind":"issue"}`)
	writeRef(t, ref, "https://github.com/acme/widgets/issues/9\n")
	r.s.Launcher.Config().Fleets[0].Harnesses = nil
	r.endTurn(t)

	waitUntil(t, "the handing_failed record", func() bool { return len(outcomeLines(t, r.home, "saltpaw", "handing_failed")) > 0 })
	if !r.afloat() {
		t.Fatal("the ship was stopped for a relaunch that could not happen")
	}
	if got := outcomeLines(t, r.home, "saltpaw", "stopped"); len(got) != 0 {
		t.Errorf("stopped records = %v, want none", got)
	}
}
