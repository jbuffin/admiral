// The merge method end to end: GitHub's allowed methods reach the ship, the engineer's saved choice rules every merge.
package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

func (w *world) putMergeMethod(t *testing.T, ship shipJSON, method string) (int, string) {
	t.Helper()
	return w.sendAsEngineer(t, http.MethodPut, "/api/ships/"+ship.Session+"/merge-method", map[string]any{"method": method})
}

func TestTheShipListsTheMethodsTheRepoAllowsAndTheMergeUsesTheSavedOne(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.defaultMergeMethod("MERGE")
	g.allowedMergeMethods("merge", "squash")
	g.prReady(layer1)
	w.start()
	ship := moorPRs(t, w, layer1)
	w.kickMoored()
	got := byName(w.in.waitShipsList(t, "the PR read ready with the allowed methods served", func(l []shipJSON) bool {
		sh := byName(l)[ship.Name]
		return len(sh.PRs) == 1 && sh.PRs[0].Ready && len(sh.MergeMethods) > 0
	}))[ship.Name]
	if !slices.Equal(got.MergeMethods, []string{"merge", "squash"}) || got.MergeMethodDefault != "merge" || got.MergeMethod != "merge" {
		t.Errorf("ship methods = %v default %q effective %q, want [merge squash], merge and merge", got.MergeMethods, got.MergeMethodDefault, got.MergeMethod)
	}

	if code, body := send(t, http.MethodPut, w.in.LocalURL+"/api/ships/"+ship.Session+"/merge-method", map[string]any{"method": "squash"}); code != http.StatusForbidden {
		t.Errorf("PUT merge-method without the merge token = %d %s, want 403", code, body)
	}
	if code, body := w.putMergeMethod(t, ship, "rebase"); code < 400 || code >= 500 {
		t.Errorf("PUT merge-method rebase when the repo does not allow it = %d %s, want a 4xx", code, body)
	}
	if code, body := w.putMergeMethod(t, ship, "squash"); code != http.StatusOK {
		t.Fatalf("PUT merge-method squash = %d, want 200: %s", code, body)
	}
	w.in.waitShipsList(t, "the saved method shown", func(l []shipJSON) bool { return byName(l)[ship.Name].MergeMethod == "squash" })

	code, body := w.postMerge(t, ship, map[string]any{})
	if code != http.StatusAccepted {
		t.Fatalf("POST merge = %d, want 202: %s", code, body)
	}
	calls := g.mergeCalls()
	if len(calls) != 1 {
		t.Fatalf("merge calls = %v, want exactly one", calls)
	}
	checkPRMergeArgv(t, calls[0], layer1, "squash")
}

func TestAStackMergeUsesTheSavedMethodWhileGitHubsDefaultIsAnother(t *testing.T) {
	t.Parallel()
	w, g, ship := readyStack(t, "MERGE", layer1, layer2)
	w.in.waitShipsList(t, "the methods served", func(l []shipJSON) bool { return len(byName(l)[ship.Name].MergeMethods) == 3 })
	if code, body := w.putMergeMethod(t, ship, "squash"); code != http.StatusOK {
		t.Fatalf("PUT merge-method squash = %d, want 200: %s", code, body)
	}
	code, body := w.postMerge(t, ship, map[string]any{})
	if code != http.StatusAccepted {
		t.Fatalf("POST merge on a GitHub stack = %d, want 202: %s", code, body)
	}
	calls := g.mergeCalls()
	if len(calls) != 1 {
		t.Fatalf("merge calls = %v, want exactly one gh stack merge", calls)
	}
	if want := []string{"stack", "merge", "4", "--yes", "--merge-method", "squash"}; !slices.Equal(calls[0].Argv, want) {
		t.Errorf("argv = %q, want %q", calls[0].Argv, want)
	}
}

func TestAutoMergeLandsWithTheSavedMethodWhileGitHubsDefaultIsAnother(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.defaultMergeMethod("MERGE")
	g.prState(mooredPR, "OPEN")
	g.prAuthored(mooredPR, "fake-viewer", time.Now().Add(time.Hour))
	g.prChips(mooredPR, "APPROVED", "PENDING", "MERGEABLE")
	w.start()
	ship := moorPRs(t, w, mooredPR)
	w.in.waitShipsList(t, "the methods served", func(l []shipJSON) bool { return len(byName(l)[ship.Name].MergeMethods) == 3 })
	if code, body := w.putMergeMethod(t, ship, "squash"); code != http.StatusOK {
		t.Fatalf("PUT merge-method squash = %d, want 200: %s", code, body)
	}
	if code, body := w.sendAsEngineer(t, http.MethodPut, "/api/ships/"+ship.Session+"/auto-merge", map[string]any{"on": true}); code/100 != 2 {
		t.Fatalf("PUT auto-merge = %d, want success: %s", code, body)
	}

	g.prReady(mooredPR)
	w.kickMoored()
	w.waitEvent(ship.Session, "merged", 1)
	calls := g.mergeCalls()
	if len(calls) != 1 {
		t.Fatalf("merge calls = %v, want exactly one", calls)
	}
	checkPRMergeArgv(t, calls[0], mooredPR, "squash")
}

func TestTheStationAdvertisesTheMergeMethodCapability(t *testing.T) {
	t.Parallel()
	w, _ := mooring(t, "exit 0")
	w.start()
	code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/version", nil)
	var v versionView
	if code != http.StatusOK || json.Unmarshal([]byte(body), &v) != nil || !slices.Contains(v.Capabilities, "merge-method") {
		t.Errorf("GET /api/version = %d %s, want merge-method among the capabilities", code, body)
	}
}
