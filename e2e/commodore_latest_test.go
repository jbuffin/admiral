// The latest Commodore in a running Admiral: the test build's check for it, and updating to it.
package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeMarketplace is the GitHub contents API for a repo whose Commodore plugin is at version.
func fakeMarketplace(t *testing.T, version string) *httptest.Server {
	const contents = "/repos/jbuffin/skills/contents/"
	gh := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case contents + ".claude-plugin/marketplace.json":
			_, _ = rw.Write([]byte(`{"plugins":[{"name":"jasonbuffin","source":"./skills"}]}`))
		case contents + "skills/.claude-plugin/plugin.json":
			_, _ = fmt.Fprintf(rw, `{"version":%q}`, version)
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(gh.Close)
	return gh
}

func TestCommodoreLatest_TheTestBuildAsksOnlyTheServerItIsGiven(t *testing.T) {
	t.Parallel()
	gh := fakeMarketplace(t, "3.8.1")
	// Anything bound for the internet goes through this proxy, which notes where to and refuses.
	var mu sync.Mutex
	var sought []string
	proxy := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sought = append(sought, r.Host)
		mu.Unlock()
		http.Error(rw, "no network in tests", http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	askedForGitHub := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(sought, "api.github.com:443")
	}

	unset := newWorld(t)
	unset.extra = []string{"ADMIRAL_COMMODORE_FIRST_CHECK=10ms", "HTTPS_PROXY=" + proxy.URL, "NO_PROXY=", "no_proxy="}
	unset.start()

	set := newWorld(t)
	set.extra = []string{"ADMIRAL_COMMODORE_FIRST_CHECK=10ms", "ADMIRAL_COMMODORE_TEST_URL=" + gh.URL}
	in := set.start()

	eventually(t, "the status naming the latest Commodore", func() (bool, string) {
		code, body := send(t, http.MethodGet, in.LocalURL+"/api/commodore/status", nil)
		var got struct{ Docks []struct{ Latest string } }
		if code != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || len(got.Docks) == 0 {
			return false, body
		}
		return got.Docks[0].Latest == "3.8.1", body
	})
	holdThat(t, "an Admiral with no test URL asked for api.github.com", func() bool { return !askedForGitHub() })
}

func TestCommodoreLatest_UpdateBringsEachHarnessesDockUpToDateInItsOwnDirectory(t *testing.T) {
	t.Parallel()
	gh := fakeMarketplace(t, "3.8.1")
	w := newWorld(t)
	w.extra = []string{"ADMIRAL_COMMODORE_FIRST_CHECK=10ms", "ADMIRAL_COMMODORE_TEST_URL=" + gh.URL}

	harnesses := []string{"claude", "codex", "copilot"}
	records, fleets := map[string]string{}, map[string]any{}
	for _, h := range harnesses {
		root := t.TempDir()
		records[h] = filepath.Join(root, "record")
		env := map[string]string{identityVarOf[h]: filepath.Join(root, "config"), "HOME": filepath.Join(root, "home"),
			"FAKE_RECORD_DIR": records[h], "FAKE_MARKETPLACE_VERSION": "3.8.1"}
		fleets[h] = map[string]any{"name": h, "search_roots": []string{w.work},
			h: map[string]any{"executable": w.fakeExe(h), "env": env}}

		// The dock starts with 3.8.0, installed before 3.8.1 was published.
		install := "install"
		if h == "codex" {
			install = "add"
		}
		for _, args := range [][]string{{"plugin", "marketplace", "add", "jbuffin/skills"}, {"plugin", install, "jasonbuffin@jbuffinskills"}} {
			cmd := exec.Command(w.fakeExe(h), args...)
			cmd.Env = append(w.baseEnv(), identityVarOf[h]+"="+env[identityVarOf[h]], "HOME="+env["HOME"],
				"FAKE_RECORD_DIR="+filepath.Join(root, "seed-record"), "FAKE_MARKETPLACE_VERSION=3.8.0")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("seeding %s: %v\n%s", h, err, out)
			}
		}
	}
	cfg, err := json.Marshal(map[string]any{"version": 1, "fleets": fleets})
	if err != nil {
		t.Fatal(err)
	}
	w.writeRaw(configPath(w.home), string(cfg), 0o600)
	in := w.start()

	docks := func() (map[string]string, string) {
		code, body := send(t, http.MethodGet, in.LocalURL+"/api/commodore/status", nil)
		var got struct {
			Docks []struct{ Fleet, State, Installed, Latest string }
		}
		out := map[string]string{}
		if code == http.StatusOK && json.Unmarshal([]byte(body), &got) == nil {
			for _, d := range got.Docks {
				out[d.Fleet] = d.State + " " + d.Installed + " of " + d.Latest
			}
		}
		return out, body
	}
	const behind, current = "update-available 3.8.0 of 3.8.1", "ok 3.8.1 of 3.8.1"
	eventually(t, "every dock showing an update", func() (bool, string) {
		got, body := docks()
		return got["claude"] == behind && got["codex"] == behind && got["copilot"] == behind, body
	})

	refresh := map[string]string{"claude": "marketplace update", "codex": "marketplace upgrade", "copilot": "marketplace update"}
	update := map[string]string{"claude": "update", "codex": "add", "copilot": "update"}
	for i, h := range harnesses {
		code, body := send(t, http.MethodPost, in.LocalURL+"/api/launch-orders/commodore", map[string]string{"fleet": h, "harness": h, "action": "update"})
		var answer struct{ State, Version string }
		if code != http.StatusOK || json.Unmarshal([]byte(body), &answer) != nil || answer.State != "ok" || answer.Version != "3.8.1" {
			t.Fatalf("%s update = %d %s, want 200, ok at 3.8.1", h, code, body)
		}
		ran, err := os.ReadFile(filepath.Join(records[h], "plugin-runs"))
		if err != nil {
			t.Fatal(err)
		}
		want := "plugin " + refresh[h] + " jbuffinskills\nplugin " + update[h] + " jasonbuffin@jbuffinskills"
		if got := strings.TrimSpace(string(ran)); got != want {
			t.Errorf("%s ran %q, want %q", h, got, want)
		}
		got, raw := docks()
		for j, other := range harnesses {
			state := behind
			if j <= i {
				state = current
			}
			if got[other] != state {
				t.Errorf("after updating %s, %s is %q, want %q: %s", h, other, got[other], state, raw)
			}
		}
	}
}
