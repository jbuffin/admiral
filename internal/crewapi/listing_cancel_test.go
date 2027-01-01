package crewapi_test

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// cancelWhileListing sends a GET and cancels it, as a page reload does, while gh is reading a repo's folder.
func cancelWhileListing(t *testing.T, p *pubFixture, path string) {
	t.Helper()
	gate := filepath.Join(p.gh.dir, "rest.gate")
	if out, err := exec.Command("mkfifo", gate).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.srv.Config.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p.base()+path, nil).WithContext(ctx))
	}()
	// Opening for writing returns only once gh is reading.
	held := make(chan *os.File, 1)
	go func() {
		f, err := os.OpenFile(gate, os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
		}
		held <- f
	}()
	select {
	case f := <-held:
		defer f.Close()
	case <-done:
		t.Fatal("the request ended without listing a repo")
	}
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
}

func TestAListingCanceledByItsRequestIsNotAnsweredToTheNext(t *testing.T) {
	p := newPub(t, pubOpts{})
	p.gh.healthyRepo()
	p.gh.published("bosun")

	cancelWhileListing(t, p, "/sharing")

	status, body := p.getJSON("/sharing")
	if status != 200 || body["published_error"] != "" || len(body["published"].([]any)) != 1 {
		t.Errorf("sharing after a canceled one = %d %v, want bosun published and no error", status, body)
	}
}

func TestAnUpdateCheckCanceledByItsRequestIsNotAnsweredToTheNext(t *testing.T) {
	p := newImp(t, impOpts{pubOpts: pubOpts{noRepo: true}})
	p.clockIt(t)
	p.attach(att{name: "scout"})
	listUpstream(p, "scout")

	cancelWhileListing(t, p, "/updates")

	p.updates()
	if got := p.updateOf("scout"); got == "unknown" {
		t.Errorf("after a canceled check, scout's update state = %q", got)
	}
}
