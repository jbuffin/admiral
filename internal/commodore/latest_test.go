// The latest Commodore version, read from a fake GitHub on a fake clock.
package commodore_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commodore"
)

const (
	contents        = "/repos/jbuffin/skills/contents/"
	marketplacePath = contents + ".claude-plugin/marketplace.json"
)

type clockWait struct {
	d  time.Duration
	ch chan time.Time
}

// stepClock hands every wait asked of it to the test, which decides when it ends.
type stepClock struct{ waits chan clockWait }

func (c stepClock) Now() time.Time { return time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC) }

func (c stepClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	select {
	case c.waits <- clockWait{d, ch}:
	default:
	}
	return ch
}

func (w clockWait) end() { w.ch <- time.Time{} }

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// published serves a marketplace whose jasonbuffin plugin is at source, and dir's plugin.json naming version.
// Like GitHub it serves the file only when asked for it raw.
func published(source any, dir string, version any) http.HandlerFunc {
	return files(map[string]string{
		marketplacePath: jsonText(map[string]any{"name": "jbuffinskills", "plugins": []any{
			map[string]any{"name": "other", "source": "./other"},
			map[string]any{"name": "jasonbuffin", "source": source},
		}}),
		contents + dir + "/.claude-plugin/plugin.json": jsonText(map[string]any{"name": "jasonbuffin", "version": version}),
	})
}

func files(byPath map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := byPath[r.URL.Path]
		if !ok || r.Header.Get("Accept") != "application/vnd.github.raw" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}
}

func release(version any) http.HandlerFunc { return published("./skills", "skills", version) }

type latestRig struct {
	t       *testing.T
	clock   stepClock
	check   *commodore.LatestCheck
	enabled atomic.Bool
	changed chan struct{}
	done    chan struct{}
	handler atomic.Pointer[http.HandlerFunc]
	hang    atomic.Bool

	mu    sync.Mutex
	paths []string
}

type timedOut struct{}

func (timedOut) Error() string   { return "request timed out" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

var _ net.Error = timedOut{}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (r *latestRig) serve(h http.HandlerFunc) { r.handler.Store(&h) }

func (r *latestRig) requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.paths)
}

func startLatest(t *testing.T, h http.HandlerFunc) *latestRig {
	t.Helper()
	t.Setenv("ADMIRAL_COMMODORE_FIRST_CHECK", "")
	r := &latestRig{t: t, clock: stepClock{make(chan clockWait, 64)}, changed: make(chan struct{}), done: make(chan struct{})}
	r.enabled.Store(true)
	r.serve(h)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.mu.Unlock()
		(*r.handler.Load())(w, req)
	}))
	t.Cleanup(srv.Close)
	// A hang reaches the caller as the client's timeout error, without the test waiting one out.
	client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if r.hang.Load() {
			return nil, timedOut{}
		}
		return srv.Client().Transport.RoundTrip(req)
	})}
	r.check = commodore.NewLatestCheck(commodore.LatestOptions{BaseURL: srv.URL, Client: client, Clock: r.clock,
		Enabled: r.enabled.Load, Changed: r.changed})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { r.check.Run(ctx); close(r.done) }()
	t.Cleanup(func() { cancel(); <-r.done })
	return r
}

// wait is the checker's next wait on the clock; whatever it did before asking for it is finished.
func (r *latestRig) wait(want time.Duration) clockWait {
	r.t.Helper()
	select {
	case w := <-r.clock.waits:
		if w.d != want {
			r.t.Fatalf("the check waits %v, want %v", w.d, want)
		}
		return w
	case <-r.done:
		r.t.Fatalf("Run returned, want it waiting %v", want)
		return clockWait{}
	}
}

// toggle returns once the checker has acted on the new setting: the second signal is taken only after the first.
func (r *latestRig) toggle(on bool) {
	r.t.Helper()
	r.enabled.Store(on)
	for range 2 {
		select {
		case r.changed <- struct{}{}:
		case <-r.done:
			r.t.Fatal("Run returned, want it listening for the setting")
		}
	}
}

// checked runs the first check and returns the wait for the second.
func (r *latestRig) checked() clockWait {
	r.t.Helper()
	r.wait(time.Minute).end()
	return r.wait(12 * time.Hour)
}

func (r *latestRig) wantLatest(want string) {
	r.t.Helper()
	if got := r.check.Latest(); got != want {
		r.t.Errorf("latest = %q, want %q", got, want)
	}
}

func TestLatestCommodoreIsTheVersionOfThePluginTheMarketplaceNames(t *testing.T) {
	for _, c := range []struct {
		source, dir, version string
	}{
		{"./skills", "skills", "3.8.1"},
		{"./plugin", "plugin", "4"},
		{"skills", "skills", "3.8"},
		{"./plugins/jason-buffin_1.x", "plugins/jason-buffin_1.x", "3.8.1.2"},
	} {
		t.Run(c.source, func(t *testing.T) {
			r := startLatest(t, published(c.source, c.dir, c.version))
			r.checked()
			r.wantLatest(c.version)
			want := []string{marketplacePath, contents + c.dir + "/.claude-plugin/plugin.json"}
			if got := r.requests(); !slices.Equal(got, want) {
				t.Errorf("requests = %q, want %q", got, want)
			}
		})
	}
}

func TestLatestCommodoreIsReadFromGitHubByDefault(t *testing.T) {
	var asked []string
	clock := stepClock{make(chan clockWait, 8)}
	check := commodore.NewLatestCheck(commodore.LatestOptions{Clock: clock, Enabled: func() bool { return true },
		Client: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			asked = append(asked, req.URL.String())
			return nil, timedOut{}
		})}})
	t.Setenv("ADMIRAL_COMMODORE_FIRST_CHECK", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { check.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	for _, want := range []time.Duration{time.Minute, 12 * time.Hour} {
		select {
		case w := <-clock.waits:
			if want == time.Minute {
				w.end()
			}
		case <-done:
			t.Fatalf("Run returned, want it waiting %v", want)
		}
	}
	if want := []string{"https://api.github.com" + marketplacePath}; !slices.Equal(asked, want) {
		t.Errorf("requests = %q, want %q", asked, want)
	}
}

func TestLatestCommodoreAsksNothingMoreOfAMarketplaceItCannotFollow(t *testing.T) {
	marketplace := func(body string) http.HandlerFunc { return files(map[string]string{marketplacePath: body}) }
	source := func(s any) http.HandlerFunc {
		return marketplace(jsonText(map[string]any{"plugins": []any{map[string]any{"name": "jasonbuffin", "source": s}}}))
	}
	for name, h := range map[string]http.HandlerFunc{
		"a parent folder":        source("../x"),
		"an absolute path":       source("/etc"),
		"a URL":                  source("https://example.com/plugin"),
		"an empty segment":       source("./a//b"),
		"a dot segment":          source("./."),
		"a backslash":            source(`a\b`),
		"an escape":              source("a%2fb"),
		"a query":                source("skills?ref=other"),
		"nothing":                source(""),
		"an object":              source(map[string]any{"source": "github", "repo": "someone/else"}),
		"no jasonbuffin entry":   marketplace(`{"plugins":[{"name":"other","source":"./skills"}]}`),
		"a marketplace not JSON": marketplace(`not JSON`),
		"a server error": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", http.StatusInternalServerError)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := startLatest(t, h)
			r.checked()
			r.wantLatest("")
			if got := r.requests(); !slices.Equal(got, []string{marketplacePath}) {
				t.Errorf("requests = %q, want the marketplace alone", got)
			}
		})
	}
}

func TestLatestCommodoreKeepsTheLastGoodVersionWhenACheckFails(t *testing.T) {
	huge := strings.Repeat("x", 2<<20)
	plugin := contents + "skills/.claude-plugin/plugin.json"
	market := `{"plugins":[{"name":"jasonbuffin","source":"./skills"}]}`
	for name, h := range map[string]http.HandlerFunc{
		"a pre-release":     release("3.9.0-beta"),
		"shell text":        release(`"; rm -rf`),
		"five parts":        release("3.9.0.0.1"),
		"a v prefix":        release("v3.9.0"),
		"no version":        files(map[string]string{marketplacePath: market, plugin: `{"name":"jasonbuffin"}`}),
		"a number":          release(4),
		"a plugin not JSON": files(map[string]string{marketplacePath: market, plugin: `not JSON`}),
		"a missing plugin":  files(map[string]string{marketplacePath: market}),
		"a huge plugin":     files(map[string]string{marketplacePath: market, plugin: `{"version":"3.9.0","description":"` + huge + `"}`}),
		"a huge marketplace": files(map[string]string{marketplacePath: `{"description":"` + huge + `","plugins":[{"name":"jasonbuffin","source":"./skills"}]}`,
			plugin: `{"version":"3.9.0"}`}),
		"a server error": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", http.StatusInternalServerError)
		},
		"a marketplace it cannot follow": published("../x", "skills", "3.9.0"),
		"a hang":                         nil,
	} {
		t.Run(name, func(t *testing.T) {
			r := startLatest(t, release("3.8.1"))
			next := r.checked()
			if h == nil {
				r.hang.Store(true)
			} else {
				r.serve(h)
			}
			next.end()
			r.wait(12 * time.Hour)
			r.wantLatest("3.8.1")
		})
	}
}

func TestLatestCommodoreFollowsTheUpdateCheckSetting(t *testing.T) {
	r := startLatest(t, release("3.8.1"))
	first := r.wait(time.Minute)
	if got := r.requests(); len(got) != 0 {
		t.Fatalf("requests before the first delay = %q, want none", got)
	}
	first.end()
	next := r.wait(12 * time.Hour)
	r.wantLatest("3.8.1")
	r.serve(release("3.9.0"))
	next.end()
	r.wait(12 * time.Hour)
	r.wantLatest("3.9.0")

	before := len(r.requests())
	r.toggle(false)
	r.wantLatest("")
	if got := len(r.requests()); got != before {
		t.Errorf("turning the check off made %d requests, want none", got-before)
	}

	r.toggle(true)
	r.wait(10 * time.Second).end()
	r.wait(12 * time.Hour)
	r.wantLatest("3.9.0")
}
