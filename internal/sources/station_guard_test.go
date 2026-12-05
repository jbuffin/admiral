package sources

// A paired station links a source's stack without a merge token, since that station already guarded its own engineer.

import (
	"net/http"
	"strings"
	"testing"
)

func TestAPairedStationNeedsNoMergeTokenToLinkASourcesStack(t *testing.T) {
	f, g := stackFixture(t, true, "fake-viewer", "fake-viewer")
	// Wired after the routes are registered, as the guard is.
	f.Svc.StationOf = func(r *http.Request) string { return r.Header.Get("X-Test-Station") }

	code, body := f.stack("gha", "", widgets+"41", widgets+"42")
	wantCode(t, "no station and no token", http.StatusForbidden, code, body)
	if links := g.stackLinks(); len(links) != 0 {
		t.Fatalf("a refused request linked a stack: %v", links)
	}

	req, err := http.NewRequest(http.MethodPost, f.srv.URL+"/api/sources/gha/stack",
		strings.NewReader(`{"prs":["`+widgets+`41","`+widgets+`42"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Test-Station", "station-b")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(g.stackLinks()) != 1 {
		t.Errorf("a station's request = %d with gh stack links %v, want 200 and one link", resp.StatusCode, g.stackLinks())
	}
}
