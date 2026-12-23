// What a ship on a Windows station says about a Commodore below the Windows minimum; the platform is injected.
package ships

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

const windowsCommodoreReason = "This Commodore doesn't run on Windows yet"

// pluginCommodore swaps the claude dock's loose Commodore for a plugin copy of version.
func (r *handRig) pluginCommodore(t *testing.T, version string) {
	t.Helper()
	r.removeCommodore(t)
	id := r.s.Launcher.Config().Fleets[0].Harnesses[0].Env["CLAUDE_CONFIG_DIR"]
	root := filepath.Join(id, "plugins", "cache", "jbuffinskills", "jasonbuffin", version)
	record := func(path string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		writeRef(t, path, string(b))
	}
	record(filepath.Join(root, ".claude-plugin", "plugin.json"), map[string]any{"name": "jasonbuffin", "version": version, "skills": []string{"./skills/engineering/"}})
	writeRef(t, filepath.Join(root, "skills", "engineering", "commodore", "SKILL.md"), "---\nname: commodore\n---\n")
	record(filepath.Join(id, "plugins", "installed_plugins.json"), map[string]any{"version": 2, "plugins": map[string]any{
		"jasonbuffin@jbuffinskills": []any{map[string]any{"scope": "user", "installPath": root, "version": version}}}})
	// The dock's settings may already hold other keys, which a launch needs.
	settings := map[string]any{}
	path := filepath.Join(id, "settings.json")
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &settings); err != nil {
			t.Fatal(err)
		}
	}
	settings["enabledPlugins"] = map[string]any{"jasonbuffin@jbuffinskills": true}
	record(path, settings)
}

func TestHandToCommodoreIsRefusedOnWindowsBelowTheMinimum(t *testing.T) {
	r := newHandRig(t)
	r.pluginCommodore(t, "3.9.9")
	r.turn(t, "needs_you", "stop")
	if v, ok := r.saltpaw(t)["hand_refusal"]; ok {
		t.Fatalf("hand_refusal = %v on a Mac or Linux station, want none", v)
	}
	t.Cleanup(computer.SetGOOS("windows"))

	if got := r.saltpaw(t)["hand_refusal"]; got != windowsCommodoreReason {
		t.Errorf("hand_refusal = %v, want %q", got, windowsCommodoreReason)
	}
	msg := r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict)
	if msg != windowsCommodoreReason {
		t.Errorf("refusal = %q, want %q", msg, windowsCommodoreReason)
	}
}

func TestAWindowsStationSaysWhenACommodoreShipsCommodoreIsTooOld(t *testing.T) {
	r := newHandRig(t)
	r.pluginCommodore(t, "3.9.9")
	if _, lerr := r.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: r.checkout, Model: "opus", Name: "Ledger",
		Session: "ledger", Prompt: "go", Skill: launcher.Skill{Kind: "commodore"}}); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	r.started(t, 2)
	if err := moor.Write(r.home, moor.Record{Name: "Nelson", Session: "nelson", Fleet: "work", Harness: "claude", Model: "opus",
		Skill: moor.Skill{Kind: "commodore"}, Checkout: r.checkout, PRs: []string{wakePR}, Resume: "/commodore resume run-7",
		Round: 1, MooredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// A ship launched with no skill, whose engineer typed /commodore in it.
	if err := moor.Write(r.home, moor.Record{Name: "Drake", Session: "drake", Fleet: "work", Harness: "claude", Model: "opus",
		Skill: moor.Skill{Kind: "none"}, Checkout: r.checkout, PRs: []string{wakePR}, Resume: "/commodore resume run-8",
		Round: 1, MooredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()
	listed := func() map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, sh := range r.s.List() {
			out[sh.Session] = shipJSON(t, sh)
		}
		return out
	}
	if v, ok := listed()["ledger"]["commodore_reason"]; ok {
		t.Fatalf("commodore_reason = %v on a Mac or Linux station, want none", v)
	}
	t.Cleanup(computer.SetGOOS("windows"))

	ships := listed()
	if got := ships["ledger"]["commodore_reason"]; got != windowsCommodoreReason {
		t.Errorf("the Commodore ship's commodore_reason = %v, want %q", got, windowsCommodoreReason)
	}
	if got := ships["nelson"]["commodore_reason"]; got != windowsCommodoreReason {
		t.Errorf("the moored Commodore ship's commodore_reason = %v, want %q", got, windowsCommodoreReason)
	}
	if v, ok := ships["saltpaw"]["commodore_reason"]; ok {
		t.Errorf("a ship with no skill carries commodore_reason = %v", v)
	}
	if got := ships["drake"]["commodore_reason"]; got != windowsCommodoreReason {
		t.Errorf("a ship that resumes Commodore has commodore_reason = %v, want %q", got, windowsCommodoreReason)
	}
	if _, lerr := r.s.Wake(context.Background(), "drake", ""); lerr == nil || lerr.Msg != windowsCommodoreReason {
		t.Errorf("waking it = %+v, want the refusal %q", lerr, windowsCommodoreReason)
	}
}

func TestAWindowsStationRefusesACommodoreTypedAsAWakesText(t *testing.T) {
	r := newHandRig(t)
	r.pluginCommodore(t, "3.9.9")
	moored := func(session string) {
		t.Helper()
		if err := moor.Write(r.home, moor.Record{Name: session, Session: session, Fleet: "work", Harness: "claude", Model: "opus",
			Skill: moor.Skill{Kind: "none"}, Checkout: r.checkout, PRs: []string{wakePR}, Round: 1, MooredAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		r.s.mooredMu.Lock()
		r.s.mooredLoaded = false
		r.s.mooredMu.Unlock()
	}
	refused := []string{"/commodore", "$commodore run", "/jasonbuffin:commodore\nbuild the stack", "  $jasonbuffin:commodore"}
	allowed := []string{"tell me what /commodore does", "/commodore/x is broken"}
	for i, text := range allowed {
		session := fmt.Sprintf("allowed%d", i)
		moored(session)
		t.Cleanup(computer.SetGOOS("windows"))
		if _, lerr := r.s.Wake(context.Background(), session, text); lerr != nil {
			t.Errorf("Wake(%q) on Windows = %+v, want accepted", text, lerr)
		}
	}
	moored("kept")
	for _, text := range refused {
		_, lerr := r.s.Wake(context.Background(), "kept", text)
		if lerr == nil || lerr.Msg != windowsCommodoreReason || lerr.Status != http.StatusConflict {
			t.Errorf("Wake(%q) on Windows = %+v, want a 409 saying %q", text, lerr, windowsCommodoreReason)
		}
	}
	computer.SetGOOS("darwin")
	for i, text := range refused {
		session := fmt.Sprintf("mac%d", i)
		moored(session)
		if _, lerr := r.s.Wake(context.Background(), session, text); lerr != nil {
			t.Errorf("Wake(%q) on a Mac = %+v, want accepted", text, lerr)
		}
	}
}
