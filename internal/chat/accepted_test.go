// Chat commitments and campaign work-on for Codex follow the fleet's accepted risks.
package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/riskaccept"
)

// TestMain pins the platform: the Linux lists are shorter than the Mac's, so a runner would accept a different set.
func TestMain(m *testing.M) {
	autopilotgate.SetPlatform("darwin")
	os.Exit(m.Run())
}

// codexHome gives fleet home a codex dock beside its proven claude, which the advisor runs on.
func codexHome(t *testing.T) func(*Service) {
	return func(s *Service) {
		roots := filepath.Join(s.Home, "code")
		raw, _ := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{
			"home": map[string]any{"name": "Home", "search_roots": []string{roots}, "clone_root": filepath.Join(s.Home, "clones"),
				"claude": map[string]any{"executable": testexe.Program()}, "codex": map[string]any{"executable": testexe.Program()}},
		}})
		cfg, err := config.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		s.Config = func() *config.Config { return cfg }
	}
}

func acceptCodex(t *testing.T, home string) {
	t.Helper()
	ids := []string{}
	for _, r := range riskaccept.Risks("codex", "darwin") {
		ids = append(ids, r.ID)
	}
	if _, err := (&riskaccept.Store{Home: home}).Accept("home", "codex", "darwin", ids, "1.0.0"); err != nil {
		t.Fatal(err)
	}
}

func wantAcceptanceNamed(t *testing.T, code int, body string) {
	t.Helper()
	msg := strings.ToLower(body)
	if code != http.StatusUnprocessableEntity || !strings.Contains(msg, "home") || !strings.Contains(msg, "codex") ||
		!(strings.Contains(msg, "mac") || strings.Contains(msg, "darwin")) {
		t.Errorf("unaccepted = %d %s, want 422 naming the missing acceptance: fleet home, Codex, the Mac", code, body)
	}
}

func TestACodexLaunchCommitmentNeedsTheFleetsAcceptance(t *testing.T) {
	t.Parallel()
	r := newPromiseRigWith(t, codexHome(t))
	body := r.body(sailed, "launch", strings.Replace(r.launch(""), `"claude"`, `"codex"`, 1))

	rec := r.do("POST", "/api/chat/commitments", body, "home")
	wantAcceptanceNamed(t, rec.Code, rec.Body.String())

	acceptCodex(t, r.home)
	if rec := r.do("POST", "/api/chat/commitments", body, "home"); rec.Code != http.StatusCreated {
		t.Errorf("accepted = %d %s, want 201", rec.Code, rec.Body)
	}
}

func TestWorkingOnACampaignWithCodexNeedsTheFleetsAcceptance(t *testing.T) {
	t.Parallel()
	ff := &fakeFollow{fleet: "home"}
	r := newPromiseRigWith(t, func(s *Service) {
		codexHome(t)(s)
		s.FollowCampaign, s.CampaignFleet, s.FollowedCampaign = ff.follow, ff.owner, ff.followed
	})

	code, _, body := r.workOn(t, "acme/widgets#20", "codex", "home")
	wantAcceptanceNamed(t, code, body)

	acceptCodex(t, r.home)
	if code, c, body := r.workOn(t, "acme/widgets#20", "codex", "home"); code != http.StatusCreated || c.Harness != "codex" {
		t.Errorf("accepted = %d %s, want 201 with a codex commitment", code, body)
	}
}
