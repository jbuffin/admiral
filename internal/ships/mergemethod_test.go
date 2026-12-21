// The merge method of a repository: the saved choice, what GitHub allows, and where every merge reads it.
package ships

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

type methodRig struct {
	*mooredFixture
	g   *pollGitHub
	cfg *config.Manager
}

// newMethodRig has GitHub's default MERGE for acme/widgets, all three methods allowed, and the work fleet's config in a real Manager
// holding fleetJSON's merge_methods (empty for none).
func newMethodRig(t *testing.T, mergeMethods string) *methodRig {
	t.Helper()
	g := &pollGitHub{method: "merge"}
	g.set(prSeven, ownStatus())
	g.set(prNine, ownStatus())
	f := mooredService(t, map[string]*pollGitHub{"work": g})
	dir := t.TempDir()
	fleet := `"work":{"name":"Work","claude":{}`
	if mergeMethods != "" {
		fleet += `,"merge_methods":` + mergeMethods
	}
	fleet += `}`
	if err := writeConfig(dir, `{"version":1,"fleets":{`+fleet+`}}`); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cfg.Close)
	f.s.Launcher.Config = cfg.Current
	f.s.SaveMergeMethod = cfg.SetMergeMethod
	t.Cleanup(f.s.landings.Wait)
	return &methodRig{mooredFixture: f, g: g, cfg: cfg}
}

func writeConfig(dir, body string) error {
	return os.WriteFile(dir+"/config.json", []byte(body), 0o644)
}

func (r *methodRig) saved(t *testing.T) map[string]string {
	t.Helper()
	f, ok := r.cfg.Current().Fleet("work")
	if !ok {
		t.Fatal("no work fleet")
	}
	return f.MergeMethods
}

func (r *methodRig) put(session, body string) *httptest.ResponseRecorder {
	return serveWithToken(r.mux, "PUT", "/api/ships/"+session+"/merge-method", body, "")
}

func (r *methodRig) shipOf(t *testing.T, name string) Ship {
	t.Helper()
	sh, ok := r.ship(t, name)
	if !ok {
		t.Fatalf("no ship %s", name)
	}
	return sh
}

// polled moors the ship and lets a poll learn the repository's methods, which the ship's JSON shows only after that.
func (r *methodRig) polled(t *testing.T, name string, prs ...string) string {
	t.Helper()
	session := r.moor(t, name, "work", prs...)
	r.s.PollMoored(context.Background())
	return session
}

func TestAShipAndItsMergeActUseTheSavedMethodOnlyWhenTheRepoAllowsIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		saved   string   // merge_methods in the fleet's config
		allowed []string // what GitHub allows
		def     string   // GitHub's default
		want    string   // the method the ship shows and the Merge act runs
	}{
		"saved and allowed":               {`{"acme/widgets":"squash"}`, []string{"merge", "squash"}, "merge", "squash"},
		"saved but not allowed":           {`{"acme/widgets":"rebase"}`, []string{"merge", "squash"}, "squash", "squash"},
		"nothing saved":                   {``, []string{"merge", "squash"}, "merge", "merge"},
		"saved for another repo":          {`{"acme/gadgets":"squash"}`, []string{"merge", "squash"}, "merge", "merge"},
		"saved in another case":           {`{"ACME/Widgets":"squash"}`, []string{"merge", "squash", "rebase"}, "merge", "squash"},
		"saved, allowed, rebase vs merge": {`{"acme/widgets":"rebase"}`, []string{"merge", "squash", "rebase"}, "merge", "rebase"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMethodRig(t, c.saved)
			r.g.setMethods(c.def, c.allowed...)
			session := r.polled(t, "Nelson", prSeven)

			sh := r.shipOf(t, "Nelson")
			if sh.MergeMethod != c.want {
				t.Errorf("ship merge_method = %q, want %q", sh.MergeMethod, c.want)
			}
			if !slices.Equal(sh.MergeMethods, c.allowed) || sh.MergeMethodDefault != c.def {
				t.Errorf("ship merge_methods = %v, merge_method_default = %q, want %v and %s", sh.MergeMethods, sh.MergeMethodDefault, c.allowed, c.def)
			}

			rec := r.post("/api/ships/" + session + "/merge")
			if rec.Code != http.StatusAccepted {
				t.Fatalf("POST merge = %d %s, want 202", rec.Code, rec.Body)
			}
			if want := "pr " + prSeven + " " + c.want; !slices.Equal(r.g.mergeLog(), []string{want}) {
				t.Errorf("merges = %q, want %q", r.g.mergeLog(), want)
			}
		})
	}
}

func TestAShipShowsNoMergeMethodsUntilTheyAreKnown(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, `{"acme/widgets":"squash"}`)
	r.g.methodErr = errors.New("GitHub is down")
	r.polled(t, "Nelson", prSeven)

	raw, _ := json.Marshal(r.shipOf(t, "Nelson"))
	for _, key := range []string{`"merge_method"`, `"merge_methods"`, `"merge_method_default"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("ship JSON = %s, want no %s before GitHub's methods are known", raw, key)
		}
	}
}

func TestAutoMergeLandsWithTheSavedMethod(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, `{"acme/widgets":"squash"}`)
	r.moorAuto(t, "Nelson", "work", prSeven)

	r.s.PollMoored(context.Background())
	r.s.landings.Wait()

	if want := "pr " + prSeven + " squash"; !slices.Equal(r.g.mergeLog(), []string{want}) {
		t.Errorf("auto-merge ran %q, want %q though GitHub's default is merge", r.g.mergeLog(), want)
	}
}

func TestAnAutoMergeRefusedForItsMethodTriesAgainWithTheDefaultOnTheNextPoll(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, `{"acme/widgets":"squash"}`)
	r.g.mu.Lock()
	r.g.mergeErr = errors.New("Squash merges are not allowed on this repository.")
	r.g.mu.Unlock()
	r.moorAuto(t, "Nelson", "work", prSeven)

	r.s.PollMoored(context.Background())
	r.s.landings.Wait()
	if want := "pr " + prSeven + " squash"; !slices.Equal(r.g.mergeLog(), []string{want}) {
		t.Fatalf("first attempt ran %q, want %q", r.g.mergeLog(), want)
	}

	r.g.mu.Lock()
	r.g.mergeErr = nil
	r.g.mu.Unlock()
	r.g.setMethods("merge", "merge") // the repo stopped allowing squash; the PR's own status has not changed
	r.s.PollMoored(context.Background())
	r.s.landings.Wait()
	want := []string{"pr " + prSeven + " squash", "pr " + prSeven + " merge"}
	if got := r.g.mergeLog(); !slices.Equal(got, want) {
		t.Errorf("merges = %q, want the default method tried after the refusal: %q", got, want)
	}
}

func TestPUTMergeMethodSavesItForTheFleetsRepoAndEveryShipOfItShowsIt(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, `{"acme/gadgets":"rebase"}`)
	r.moor(t, "Hood", "work", prNine) // moored before the first poll loads the records
	nelson := r.polled(t, "Nelson", prSeven)

	rec := r.put(nelson, `{"method":"squash"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT merge-method = %d %s, want 200", rec.Code, rec.Body)
	}
	var got struct {
		MergeMethod        string   `json:"merge_method"`
		MergeMethods       []string `json:"merge_methods"`
		MergeMethodDefault string   `json:"merge_method_default"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer %s: %v", rec.Body, err)
	}
	if got.MergeMethod != "squash" || got.MergeMethodDefault != "merge" || !slices.Equal(got.MergeMethods, []string{"merge", "squash", "rebase"}) {
		t.Errorf("answered %s, want squash chosen, merge the default and all three allowed", rec.Body)
	}
	if s := r.saved(t); s["acme/widgets"] != "squash" || s["acme/gadgets"] != "rebase" {
		t.Errorf("saved merge_methods = %v, want widgets squash and gadgets rebase kept", s)
	}
	r.s.PollMoored(context.Background())
	for _, name := range []string{"Nelson", "Hood"} {
		if sh := r.shipOf(t, name); sh.MergeMethod != "squash" {
			t.Errorf("%s shows merge_method %q, want squash", name, sh.MergeMethod)
		}
	}
}

func TestPUTMergeMethodReadsGitHubAgainBeforeItValidates(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	r.g.setMethods("merge", "merge")
	session := r.polled(t, "Nelson", prSeven)
	r.g.setMethods("merge", "merge", "squash") // the repo's settings changed since the poll

	rec := r.put(session, `{"method":"squash"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT squash after GitHub started allowing it = %d %s, want 200", rec.Code, rec.Body)
	}
	if got := r.saved(t)["acme/widgets"]; got != "squash" {
		t.Errorf("saved = %q, want squash", got)
	}
}

func TestPUTMergeMethodRefusesAMethodTheRepoDoesNotAllow(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	r.g.setMethods("merge", "merge", "squash")
	session := r.polled(t, "Nelson", prSeven)

	for _, body := range []string{`{"method":"rebase"}`, `{"method":"fast-forward"}`, `{"method":7}`, `not json`} {
		rec := r.put(session, body)
		want := http.StatusConflict
		if !strings.Contains(body, "rebase") {
			want = http.StatusBadRequest
		}
		if rec.Code != want || strings.TrimSpace(rec.Body.String()) == "" {
			t.Errorf("PUT %s = %d %s, want %d with a reason", body, rec.Code, rec.Body, want)
		}
	}
	if s := r.saved(t); len(s) != 0 {
		t.Errorf("saved = %v after refused requests, want none", s)
	}
}

func TestPUTMergeMethodRefusesAShipThatIsNotMoored(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	rec := r.put("no-such-ship", `{"method":"squash"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("PUT for a ship that is not moored = %d %s, want 404", rec.Code, rec.Body)
	}
	if s := r.saved(t); len(s) != 0 {
		t.Errorf("saved = %v, want none", s)
	}
}

func TestPUTMergeMethodWhenGitHubCannotBeReadAnswersLikeAFailedMerge(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	session := r.polled(t, "Nelson", prSeven)
	r.g.mu.Lock()
	r.g.methodErr = errors.New("default merge method lookup failed: HTTP 502")
	r.g.mu.Unlock()

	rec := r.put(session, `{"method":"squash"}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "HTTP 502") {
		t.Errorf("PUT while GitHub fails = %d %s, want 502 with GitHub's reason", rec.Code, rec.Body)
	}
	if s := r.saved(t); len(s) != 0 {
		t.Errorf("saved = %v, want none", s)
	}
}

func TestPUTMergeMethodWithAnEmptyMethodGoesBackToGitHubsDefault(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, `{"acme/widgets":"squash"}`)
	session := r.polled(t, "Nelson", prSeven)

	rec := r.put(session, `{"method":""}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"merge_method":"merge"`) {
		t.Fatalf("PUT empty = %d %s, want 200 showing the default merge", rec.Code, rec.Body)
	}
	if s := r.saved(t); len(s) != 0 {
		t.Errorf("saved = %v, want the entry removed", s)
	}
	r.s.PollMoored(context.Background())
	if sh := r.shipOf(t, "Nelson"); sh.MergeMethod != "merge" {
		t.Errorf("ship merge_method = %q after clearing, want merge", sh.MergeMethod)
	}
}

func TestPUTMergeMethodNeedsTheMergeTokenAndNotEvenAdmiralBotSkipsIt(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	session := r.polled(t, "Nelson", prSeven)
	mux := guardedMux(r.s)
	path := "/api/ships/" + session + "/merge-method"

	if rec := serveWithToken(mux, "PUT", path, `{"method":"squash"}`, ""); rec.Code != http.StatusForbidden {
		t.Errorf("PUT without the merge token = %d %s, want 403", rec.Code, rec.Body)
	}
	if rec := asAdmiralBot(mux, "work", "PUT", path, `{"method":"squash"}`); rec.Code != http.StatusForbidden {
		t.Errorf("PUT by AdmiralBot = %d %s, want 403", rec.Code, rec.Body)
	}
	if s := r.saved(t); len(s) != 0 {
		t.Errorf("saved = %v after refused requests, want none", s)
	}
	if rec := serveWithToken(mux, "PUT", path, `{"method":"squash"}`, "fake-token-merge"); rec.Code != http.StatusOK {
		t.Errorf("PUT with the merge token = %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestPUTMergeMethodWithoutAMergeGuardIsForbidden(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	session := r.polled(t, "Nelson", prSeven)
	r.s.MergeGuard = nil
	mux := http.NewServeMux()
	r.s.Routes(mux)

	if rec := serveWithToken(mux, "PUT", "/api/ships/"+session+"/merge-method", `{"method":"squash"}`, ""); rec.Code != http.StatusForbidden {
		t.Errorf("PUT with no guard = %d %s, want 403", rec.Code, rec.Body)
	}
}

func TestAFailedMergeMakesTheNextPollReadTheRepoMethodsAgain(t *testing.T) {
	t.Parallel()
	r := newMethodRig(t, "")
	r.g.setMethods("merge", "merge")
	session := r.polled(t, "Nelson", prSeven)
	r.g.setMethods("merge", "merge", "squash") // changed on GitHub; the cache never expires by itself
	r.s.PollMoored(context.Background())
	if sh := r.shipOf(t, "Nelson"); !slices.Equal(sh.MergeMethods, []string{"merge"}) {
		t.Fatalf("merge_methods = %v before any failure, want the cached [merge]", sh.MergeMethods)
	}

	r.g.mu.Lock()
	r.g.mergeErr = errors.New("Merge commits are not allowed on this repository.")
	r.g.mu.Unlock()
	if rec := r.post("/api/ships/" + session + "/merge"); rec.Code != http.StatusBadGateway {
		t.Fatalf("POST merge = %d %s, want 502", rec.Code, rec.Body)
	}

	r.s.PollMoored(context.Background())
	if sh := r.shipOf(t, "Nelson"); !slices.Equal(sh.MergeMethods, []string{"merge", "squash"}) {
		t.Errorf("merge_methods = %v after a failed merge and a poll, want [merge squash] re-read", sh.MergeMethods)
	}
}
