// Auto-merge end to end: the engineer turns it on, and Admiral lands the pull request once GitHub allows it and no check is failing or running.
package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

// sendAsEngineer sends the request the shell sends, with the merge token from its page.
func (w *world) sendAsEngineer(t *testing.T, method, path string, body any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(method, w.in.LocalURL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admiral-Merge-Token", w.pageMergeToken(t))
	resp, err := client().Do(req.WithContext(testCtx(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// landsOnlyOnceReady holds a moored ship on a PR with pending checks, then turns it green and wants Admiral's own merge.
func landsOnlyOnceReady(t *testing.T, w *world, g *fakeGH, ship shipJSON) {
	t.Helper()
	w.kickMoored()
	w.in.waitShipsList(t, "the poll read the PR's pending checks", func(l []shipJSON) bool {
		prs := byName(l)[ship.Name].PRs
		return len(prs) == 1 && prs[0].Checks == "PENDING"
	})
	holdThat(t, "gh merged a PR that was not ready", func() bool { return len(g.mergeCalls()) == 0 })

	g.prReady(mooredPR)
	w.kickMoored()

	ev := lastOf(w.waitEvent(ship.Session, "merged", 1), "merged")
	if ev["auto"] != true {
		t.Errorf("merged = %v, want it marked auto", ev)
	}
	w.in.waitShipsList(t, "the ship sailed off", func(l []shipJSON) bool { _, ok := byName(l)[ship.Name]; return !ok })
	calls := g.mergeCalls()
	if len(calls) != 1 {
		t.Fatalf("merge calls = %v, want exactly one", calls)
	}
	checkPRMergeArgv(t, calls[0], mooredPR, "squash")
}

func pendingPR(g *fakeGH) {
	g.defaultMergeMethod("SQUASH")
	g.prState(mooredPR, "OPEN")
	g.prAuthored(mooredPR, "fake-viewer", time.Now().Add(time.Hour))
	g.prChips(mooredPR, "APPROVED", "PENDING", "MERGEABLE")
}

func TestAutopilotAutoMergeLaunchLandsItsPRWhenReady(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	pendingPR(g)
	w.proveGuard("f")
	w.start()

	req := w.order("f", "claude", "widgets", commodore, "do it")
	req["autopilot"], req["auto_merge"] = true, true
	code, body := w.sendAsEngineer(t, http.MethodPost, "/api/ships", req)
	if code != http.StatusCreated {
		t.Fatalf("POST /api/ships = %d, want 201: %s", code, body)
	}
	ship := decodeShip(t, body)
	w.exitWith(ship, mooredReport(mooredPR))
	w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })

	landsOnlyOnceReady(t, w, g, ship)
}

func TestAutoMergeTurnedOnForAMooredShipLandsItsPRWhenReady(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	pendingPR(g)
	w.start()
	ship := moorPRs(t, w, mooredPR)
	path := "/api/ships/" + ship.Session + "/auto-merge"

	if code, body := send(t, http.MethodPut, w.in.LocalURL+path, map[string]any{"on": true}); code != http.StatusForbidden {
		t.Errorf("PUT without the merge token = %d %s, want 403", code, body)
	}
	if code, body := w.sendAsEngineer(t, http.MethodPut, path, map[string]any{"on": true}); code/100 != 2 {
		t.Fatalf("PUT auto-merge = %d, want success: %s", code, body)
	}

	landsOnlyOnceReady(t, w, g, ship)
}
