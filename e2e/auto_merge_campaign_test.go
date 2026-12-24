// Auto-merge for a campaign end to end: a child of a campaign AdmiralBot works on lands, switched on at the start or later.
package e2e

import (
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// mooredCampaignChild has the campaign page's button message reach AdmiralBot's pane, then AdmiralBot work on the campaign with extra
// work_on_campaign arguments the way that message asks, until its child moors on a pending PR.
func mooredCampaignChild(t *testing.T, message string, extra map[string]any) (*world, *fakeGH, shipJSON) {
	t.Helper()
	var g *fakeGH
	c := newBotWorld(t, botOpts{chatShipCue: []string{"wait go", "exit 0"}, sources: func(w *world) string {
		g = w.newFakeGH()
		g.token("", "fake-token-chat")
		return rawSourcesIn(chatFleet, srcDef{Key: "gh", Plugin: "github", Name: "GitHub", Settings: map[string]any{"views": []any{}}})
	}})
	w := c.world
	cfgRaw, err := os.ReadFile(configPath(w.home))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatal(err)
	}
	shipRoots := filepath.Join(w.root, "ship-roots")
	if err := os.MkdirAll(shipRoots, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg["fleets"].(map[string]any)["ship"].(map[string]any)["search_roots"] = []string{shipRoots}
	out, _ := json.Marshal(cfg)
	writeConfig(t, w.home, string(out))
	w.checkoutOf(w.work, "widgets", "acme/widgets")
	w.proveGuard(chatFleet)
	skillDir := filepath.Join(c.cfgDir, "skills", "commodore")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: commodore\ndescription: a fake skill\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	child := campLabeled(campNode(21), "ready-for-agent")
	g.cannTree(20, campNode(20, child))
	g.cannTree(21, child)
	g.search("partof", "Part of")
	g.write("search/partof.json", `{"data":{"s0":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}},"s1":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}`)
	pendingPR(g)
	w.writeCue("record", "bracketedpaste", sessionStartCue(filepath.Join(c.cfgDir, "projects", "p", "campaign.jsonl"), "startup"), "mcp work", "wait go", "exit 0")
	w.start()
	c.start()
	if code, body := postChatMessageOnceUp(t, w.in.LocalURL, message); code != http.StatusOK {
		t.Fatalf("POST /api/chat/chat/messages = %d, want 200: %s", code, body)
	}
	c.waitStdin("\x1b[200~" + message + "\x1b[201~\r")
	args := map[string]any{"reference": "acme/widgets#20", "harness": "claude"}
	maps.Copy(args, extra)
	if r := c.mcpCall("work", "work_on_campaign", args); r.IsError {
		t.Fatalf("work_on_campaign = %+v", r)
	}
	var ship shipJSON
	waitCond(t, "a ship launched for the child", func() bool {
		for _, s := range w.in.ships(t) {
			if s.Fleet == chatFleet && s.Via == "admiralbot" {
				ship = s
				return true
			}
		}
		return false
	})
	w.exitWith(ship, mooredReport(mooredPR))
	w.in.waitShipsList(t, "the child moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	return w, g, ship
}

func TestAutoMergeSwitchedOnForAWorkedCampaignLandsItsMooredChild(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux")
	}
	t.Parallel()
	w, g, ship := mooredCampaignChild(t, "work on acme/widgets#20", nil)
	g.prReady(mooredPR)
	w.kickMoored()
	w.in.waitShipsList(t, "the poll read the ready PR", func(l []shipJSON) bool {
		prs := byName(l)[ship.Name].PRs
		return len(prs) == 1 && prs[0].Checks == "SUCCESS"
	})
	holdThat(t, "gh merged a child of a campaign without auto-merge", func() bool { return len(g.mergeCalls()) == 0 })

	_, body := send(t, http.MethodGet, w.in.LocalURL+"/api/chat/"+chatFleet+"/commitments", nil)
	var listed struct {
		Commitments []struct {
			ID string `json:"id"`
		} `json:"commitments"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil || len(listed.Commitments) != 1 {
		t.Fatalf("commitments = %s (%v), want one", body, err)
	}
	path := "/api/chat/" + chatFleet + "/commitments/" + listed.Commitments[0].ID + "/auto-merge"
	if code, body := send(t, http.MethodPut, w.in.LocalURL+path, map[string]any{"on": true}); code != http.StatusForbidden {
		t.Errorf("PUT without the merge token = %d %s, want 403", code, body)
	}
	if code, body := w.sendAsEngineer(t, http.MethodPut, path, map[string]any{"on": true}); code != http.StatusOK {
		t.Fatalf("PUT auto-merge = %d, want 200: %s", code, body)
	}
	_, body = send(t, http.MethodGet, w.in.LocalURL+"/api/campaigns", nil)
	var page struct {
		Campaigns []struct {
			Commitment struct {
				AutoMerge bool `json:"auto_merge"`
			} `json:"commitment"`
		} `json:"campaigns"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Campaigns) != 1 || !page.Campaigns[0].Commitment.AutoMerge {
		t.Errorf("campaigns = %s (%v), want the one campaign's commitment with auto_merge", body, err)
	}
	w.kickMoored()

	if ev := lastOf(w.waitEvent(ship.Session, "merged", 1), "merged"); ev["auto"] != true {
		t.Errorf("merged = %v, want it marked auto", ev)
	}
	if calls := g.mergeCalls(); len(calls) != 1 {
		t.Fatalf("merge calls = %v, want exactly one", calls)
	}
}

func TestWorkOnACampaignWithAutoMergeLandsItsChildOnceReady(t *testing.T) {
	if testing.Short() {
		t.Skip("needs tmux")
	}
	t.Parallel()
	w, g, ship := mooredCampaignChild(t, "work on acme/widgets#20 with auto-merge on", map[string]any{"auto_merge": true})
	landsOnlyOnceReady(t, w, g, ship)
}
