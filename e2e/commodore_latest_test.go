// The test build's check for the latest Commodore, in a running Admiral.
package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

func TestCommodoreLatest_TheTestBuildAsksOnlyTheServerItIsGiven(t *testing.T) {
	t.Parallel()
	const contents = "/repos/jbuffin/skills/contents/"
	gh := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case contents + ".claude-plugin/marketplace.json":
			_, _ = rw.Write([]byte(`{"plugins":[{"name":"jasonbuffin","source":"./skills"}]}`))
		case contents + "skills/.claude-plugin/plugin.json":
			_, _ = rw.Write([]byte(`{"version":"3.8.1"}`))
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(gh.Close)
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
