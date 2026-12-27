package conformance

import (
	"errors"
	"maps"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

func optionsIf(t *testing.T, factory Factory, bot string) {
	sub(t, "a conditional write applies only while every held value stands", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("cas", false)
		to := sessionhost.PaneTarget(s.pane)
		// The reason holds what a tmux format or command line would read as its own.
		const reason = `permission, #{pane_id} "quoted" 'and' }; $HOME`
		r.set(to, set("state", "needs_you"), set("reason", reason), set("url", "u"))
		held := map[string]string{"state": "needs_you", "reason": reason, "stop-id": ""}
		writes := []sessionhost.Option{{Name: "reason", Value: "stop"}, {Name: "url", Unset: true}, {Name: "title", Value: reason}}

		for name, value := range map[string]string{"state": "working", "reason": "question", "stop-id": "1"} {
			wrong := maps.Clone(held)
			wrong[name] = value
			wrote, err := r.h.SetPaneOptionsIf(r.ctx, s.pane, wrong, writes)
			if err != nil || wrote {
				t.Errorf("with %s held as %q: wrote %v, %v; want nothing written", name, value, wrote, err)
			}
		}
		if got, err := r.h.ReadOptions(r.ctx, to, []string{"reason", "url", "title"}); err != nil || got["reason"] != reason || got["url"] != "u" || got["title"] != "" {
			t.Errorf("after refused writes: %q, %v", got, err)
		}

		wrote, err := r.h.SetPaneOptionsIf(r.ctx, s.pane, held, writes)
		if err != nil || !wrote {
			t.Fatalf("with every value standing: wrote %v, %v", wrote, err)
		}
		if wrote, err := r.h.SetPaneOptionsIf(r.ctx, s.pane, nil, []sessionhost.Option{{Name: "announced", Value: "a"}}); err != nil || !wrote {
			t.Errorf("with nothing held: wrote %v, %v", wrote, err)
		}
		values, err := r.h.ReadOptions(r.ctx, to, []string{"reason", "url", "title"})
		if err != nil || values["reason"] != "stop" || values["url"] != "" || values["title"] != reason {
			t.Errorf("after the write: %q, %v", values, err)
		}
	})

	sub(t, "a conditional write on a gone pane says so", factory, bot, func(t *testing.T, r *rig) {
		s := r.startShip("casgone", false)
		boat, err := r.h.StartPane(r.ctx, s.name, sessionhost.PaneSpec{Name: "boat", Harness: "claude", Dir: r.t.TempDir(), Env: clientEnv(), Command: []string{r.bot, s.gate}})
		if err != nil {
			t.Fatalf("StartPane: %v", err)
		}
		if err := r.h.KillPane(r.ctx, boat); err != nil {
			t.Fatalf("KillPane: %v", err)
		}
		wrote, err := r.h.SetPaneOptionsIf(r.ctx, boat, map[string]string{"state": ""}, []sessionhost.Option{{Name: "state", Value: "working"}})
		if wrote || !errors.Is(err, sessionhost.ErrPaneGone) {
			t.Errorf("wrote %v, %v; want ErrPaneGone", wrote, err)
		}
	})
}
