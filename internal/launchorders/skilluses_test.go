package launchorders_test

// Skill uses: what GET and POST /api/skill-uses keep under $ADMIRAL_HOME.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launchorders"
)

type skillUse struct {
	Name     string    `json:"name"`
	Count    int       `json:"count"`
	LastUsed time.Time `json:"last_used"`
}

func getUses(t *testing.T, base string) map[string]skillUse {
	t.Helper()
	resp, err := http.Get(base + "/api/skill-uses")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/skill-uses = %d, want 200", resp.StatusCode)
	}
	var a struct {
		Uses []skillUse `json:"uses"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		t.Fatalf("GET /api/skill-uses: %v", err)
	}
	if a.Uses == nil {
		t.Fatal(`GET /api/skill-uses has no "uses" list, want [] when nothing was used`)
	}
	uses := map[string]skillUse{}
	for _, u := range a.Uses {
		if _, twice := uses[u.Name]; twice {
			t.Errorf("%q is listed twice", u.Name)
		}
		uses[u.Name] = u
	}
	return uses
}

func (f *fixture) use(name string) {
	f.t.Helper()
	if code, body := f.do(http.MethodPost, "/api/skill-uses", map[string]string{"name": name}); code < 200 || code > 299 {
		f.t.Fatalf("POST /api/skill-uses %q = %d %s, want 2xx", name, code, body)
	}
}

func files(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSkillUsesCountAndRememberTheLastUse(t *testing.T) {
	f := newFixture(t)
	if got := getUses(t, f.srv.URL); len(got) != 0 {
		t.Fatalf("uses with nothing recorded = %v, want none", got)
	}

	before := time.Now().Add(-time.Second)
	f.use("review")
	first := getUses(t, f.srv.URL)["review"]
	if first.Count != 1 || first.LastUsed.Before(before) || first.LastUsed.After(time.Now().Add(time.Second)) {
		t.Errorf("after one use: %+v, want count 1 and last_used now", first)
	}
	f.use("plugin:tdd")
	f.use("review")

	got := getUses(t, f.srv.URL)
	if len(got) != 2 || got["review"].Count != 2 || got["plugin:tdd"].Count != 1 {
		t.Errorf("uses = %v, want review twice and plugin:tdd once", got)
	}
	// The picker orders by recency, so uses made one after another must not tie.
	if !got["review"].LastUsed.After(got["plugin:tdd"].LastUsed) || !got["plugin:tdd"].LastUsed.After(first.LastUsed) {
		t.Errorf("last_used: review first %v, plugin:tdd %v, review again %v; want each later than the one before", first.LastUsed, got["plugin:tdd"].LastUsed, got["review"].LastUsed)
	}
}

func TestSkillUsesLiveInTheirOwnFileAndOutliveTheService(t *testing.T) {
	f := newFixture(t)
	config, err := os.ReadFile(filepath.Join(f.home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	before := files(t, f.home)
	f.use("review")
	f.use("review")

	added := slices.DeleteFunc(files(t, f.home), func(p string) bool { return slices.Contains(before, p) })
	if len(added) != 1 {
		t.Errorf("new files under $ADMIRAL_HOME = %v, want one store file and no temp file left", added)
	}
	if now, _ := os.ReadFile(filepath.Join(f.home, "config.json")); string(now) != string(config) {
		t.Errorf("a use changed config.json:\n%s", now)
	}

	mux := http.NewServeMux()
	(&launchorders.Service{Home: f.home, Config: f.cfg, State: f.state}).Routes(mux)
	restarted := httptest.NewServer(mux)
	t.Cleanup(restarted.Close)
	if got := getUses(t, restarted.URL); got["review"].Count != 2 {
		t.Errorf("uses after a restart = %v, want review twice", got)
	}
}

func TestSkillUsesStartOverWhenTheStoreCannotBeRead(t *testing.T) {
	f := newFixture(t)
	before := files(t, f.home)
	f.use("review")
	added := slices.DeleteFunc(files(t, f.home), func(p string) bool { return slices.Contains(before, p) })
	if len(added) != 1 {
		t.Fatalf("new files under $ADMIRAL_HOME = %v, want the store file", added)
	}
	if err := os.WriteFile(added[0], []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := getUses(t, f.srv.URL); len(got) != 0 {
		t.Errorf("uses from a corrupt store = %v, want none", got)
	}
	f.use("tdd")
	if got := getUses(t, f.srv.URL); len(got) != 1 || got["tdd"].Count != 1 {
		t.Errorf("uses after recording over a corrupt store = %v, want tdd once", got)
	}
}

func TestSkillUsesKeepTheFiftyUsedMostRecently(t *testing.T) {
	f := newFixture(t)
	name := func(i int) string { return fmt.Sprintf("skill-%02d", i) }
	for i := range 50 {
		f.use(name(i))
	}
	if got := getUses(t, f.srv.URL); len(got) != 50 {
		t.Fatalf("kept %d of 50 uses, want all", len(got))
	}
	f.use(name(0)) // the oldest is used again, so name(1) is now the least recently used
	f.use("one-more")

	got := getUses(t, f.srv.URL)
	if _, ok := got[name(1)]; ok || len(got) != 50 {
		t.Errorf("after the 51st skill: %d kept, %s present = %v; want 50 without the least recently used", len(got), name(1), ok)
	}
	if got[name(0)].Count != 2 || got["one-more"].Count != 1 {
		t.Errorf("%s = %+v, one-more = %+v; want both kept", name(0), got[name(0)], got["one-more"])
	}
}

func TestSkillUsesAllRecordedWhenPostedAtOnce(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(f.srv.URL+"/api/skill-uses", "application/json", strings.NewReader(`{"name":"review"}`))
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				t.Errorf("POST = %d, want 2xx", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	if got := getUses(t, f.srv.URL); got["review"].Count != 20 {
		t.Errorf("count after 20 posts at once = %d, want 20", got["review"].Count)
	}
}

func TestSkillUsesAreNotRecordedForAPairedStation(t *testing.T) {
	f := newFixture(t)
	mux := http.NewServeMux()
	(&launchorders.Service{Home: f.home, Config: f.cfg, State: f.state,
		StationOf: func(r *http.Request) string { return r.Header.Get("X-Test-Station") }}).Routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/skill-uses", strings.NewReader(`{"name":"review"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test-Station", "0123456789abcdef0123456789abcdef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("POST from a paired station = %d, want 403", resp.StatusCode)
	}
	if got := getUses(t, srv.URL); len(got) != 0 {
		t.Errorf("uses after a paired station's post = %v, want none", got)
	}
	// The engineer's own post passes the same guard.
	(&fixture{t: t, srv: srv}).use("review")
	if got := getUses(t, srv.URL); got["review"].Count != 1 {
		t.Errorf("uses after the engineer's post = %v, want review once", got)
	}
}

func TestSkillUsesRefuseABadName(t *testing.T) {
	f := newFixture(t)
	post := func(body string) int {
		resp, err := http.Post(f.srv.URL+"/api/skill-uses", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	named := func(name string) string { return `{"name":` + quote(name) + `}` }
	for what, body := range map[string]string{
		"not JSON":            `{"name":`,
		"no name":             `{}`,
		"an empty name":       named(""),
		"201 bytes":           named(strings.Repeat("a", 201)),
		"67 runes, 201 bytes": named(strings.Repeat("€", 67)),
		"a slash":             named("a/b"),
		"a leading slash":     named("/review"),
		"a newline":           named("a\nb"),
		"a NUL":               named("a\x00b"),
		"a delete character":  named("a\x7fb"),
		"a bidi override":     named("a\u202eb"),
		"a zero width space":  named("a\u200bb"),
	} {
		if code := post(body); code != http.StatusBadRequest {
			t.Errorf("POST %s = %d, want 400", what, code)
		}
	}
	if got := getUses(t, f.srv.URL); len(got) != 0 {
		t.Errorf("a refused name was recorded: %v", got)
	}
	// The limit is bytes, and 200 is allowed.
	for _, name := range []string{strings.Repeat("a", 200), strings.Repeat("€", 66), "plugin:skill"} {
		f.use(name)
	}
	if got := getUses(t, f.srv.URL); len(got) != 3 {
		t.Errorf("uses = %d, want the three allowed names", len(got))
	}
}
