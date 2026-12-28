package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/home"
)

// The Join stations offer that ends `admiral setup`, against a stand-in for this Mac's server.

const (
	joinQuestion = "Join a group of stations (show a code to enter on a station already in it)?"
	joinWhere    = "Enter it on a station already in the group: Settings → Stations → Add a station, or admiral stations add with this Mac's tailnet name."
	joinExpires  = "2026-03-04T05:11:07Z"
)

type joinSetup struct {
	dir        string
	tailscale  bool
	answers    bool
	paired     bool
	mintStatus int
	refuses    bool

	mu    sync.Mutex
	mints int
}

func newJoinSetup(t *testing.T) *joinSetup {
	t.Helper()
	j := &joinSetup{dir: t.TempDir(), tailscale: true, mintStatus: http.StatusOK}
	t.Setenv("ADMIRAL_HOME", j.dir)
	return j
}

// serve starts the stand-in and points the default port at it.
func (j *joinSetup) serve(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if j.refuses {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + strings.Replace(r.URL.Path, "/api/v1/", "/api/", 1) {
		case "GET /api/ships":
			_ = json.NewEncoder(w).Encode(map[string]any{"ships": []any{}, "home": home.ID(j.dir)})
		case "GET /api/stations":
			list := []any{}
			if j.paired {
				list = append(list, map[string]string{"id": studioID, "name": "Mac Studio"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"self": map[string]string{"id": selfID, "name": "Laptop"}, "stations": list})
		case "POST /api/pairing-codes":
			j.mu.Lock()
			j.mints++
			j.mu.Unlock()
			w.WriteHeader(j.mintStatus)
			if j.mintStatus != http.StatusOK {
				_, _ = w.Write([]byte(`{"error":"could not make a code"}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"code":"ABCD-EFGH","url":"http://192.0.2.7:7420/pair?code=ABCD-EFGH","expires":%q}`, joinExpires)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	t.Setenv("ADMIRAL_PORT", u.Port())
}

// session writes config.json with no fleets, so nothing is probed, and answers with stdin.
func (j *joinSetup) session(t *testing.T, stdin string) (*session, *bytes.Buffer) {
	t.Helper()
	data := fmt.Appendf(nil, `{"version":%d,"fleets":{},"remote":{"tailscale":%v}}`, config.Version, j.tailscale)
	if _, err := config.Parse(data); err != nil || config.NeedsMigration(data) {
		t.Fatalf("bad config fixture %s: %v", data, err)
	}
	if err := os.WriteFile(filepath.Join(j.dir, config.FileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return &session{io: IO{In: strings.NewReader(stdin), Out: out, Err: &bytes.Buffer{}}, dir: j.dir, answers: j.answers}, out
}

func (j *joinSetup) offer(t *testing.T, stdin string) string {
	t.Helper()
	s, out := j.session(t, stdin)
	if err := s.offerJoin(); err != nil {
		t.Fatalf("offerJoin: %v\n%s", err, out)
	}
	return out.String()
}

func (j *joinSetup) minted() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.mints
}

func TestOfferJoinAsksOnlyOnAMacInNoGroupWithTailscaleModeOn(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*joinSetup)
		asks   bool
	}{
		{"Tailscale mode on and no paired station", func(*joinSetup) {}, true},
		{"Tailscale mode off", func(j *joinSetup) { j.tailscale = false }, false},
		{"a paired station", func(j *joinSetup) { j.paired = true }, false},
		{"answers from --answers", func(j *joinSetup) { j.answers = true }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			j := newJoinSetup(t)
			c.change(j)
			j.serve(t)
			// A "y" is waiting, so a question that should not be asked would also mint.
			out := j.offer(t, "y\n")
			if asked := strings.Contains(out, joinQuestion); asked != c.asks {
				t.Errorf("asked = %v, want %v:\n%s", asked, c.asks, out)
			}
			want := 0
			if c.asks {
				want = 1
			}
			if got := j.minted(); got != want {
				t.Errorf("minted %d codes, want %d", got, want)
			}
		})
	}
}

func TestOfferJoinDefaultsToNo(t *testing.T) {
	j := newJoinSetup(t)
	j.serve(t)
	out := j.offer(t, "\n")
	if !strings.Contains(out, joinQuestion+" [y/N]") {
		t.Errorf("want %q defaulting to no:\n%s", joinQuestion, out)
	}
	if j.minted() != 0 || strings.Contains(out, "ABCD-EFGH") {
		t.Errorf("Enter alone made a code:\n%s", out)
	}
}

func TestOfferJoinYesPrintsTheCodeAndWhereToEnterItButNoDeviceURL(t *testing.T) {
	j := newJoinSetup(t)
	j.serve(t)
	out := j.offer(t, "y\n")
	at, _ := time.Parse(time.RFC3339, joinExpires)
	for _, want := range []string{"ABCD-EFGH", "expires at " + at.Local().Format("15:04"), "single-use", joinWhere} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// Opening the /pair URL would make a device, not a station.
	for _, not := range []string{"/pair", "192.0.2.7", "Open this on the device"} {
		if strings.Contains(out, not) {
			t.Errorf("output holds %q:\n%s", not, out)
		}
	}
}

func TestOfferJoinWithNoRunningServerSaysToRunPairLater(t *testing.T) {
	j := newJoinSetup(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	t.Setenv("ADMIRAL_PORT", port)
	out := j.offer(t, "y\n")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 1 || !strings.Contains(out, "admiral pair") || !strings.Contains(out, "running") || !strings.Contains(out, "code, not the link") || !strings.Contains(out, "station already in the group") {
		t.Errorf("want one line saying to run `admiral pair` once Admiral is running and enter the code on a station:\n%q", out)
	}
	j.tailscale = false
	if out := j.offer(t, "y\n"); out != "" {
		t.Errorf("with Tailscale mode off, want nothing:\n%q", out)
	}
}

func TestOfferJoinPrintsWhyNoCodeWasMadeAndEndsSetupCleanly(t *testing.T) {
	j := newJoinSetup(t)
	j.mintStatus = http.StatusInternalServerError
	j.serve(t)
	if out := j.offer(t, "y\n"); !strings.Contains(out, "could not make a code") {
		t.Errorf("output lacks the reason:\n%s", out)
	}
}

func TestSetupEndsOfferingJoinStations(t *testing.T) {
	j := newJoinSetup(t)
	j.serve(t)
	s, out := j.session(t, "y\n")
	if err := s.probeAndOffer(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), joinQuestion) || !strings.Contains(out.String(), "ABCD-EFGH") {
		t.Errorf("setup's end did not offer to join:\n%q", out)
	}
}

func TestSetupSaysARunningAdmiralRefusedItRatherThanThatNoneRuns(t *testing.T) {
	j := newJoinSetup(t)
	j.refuses = true
	refusals(t, true)
	j.serve(t)
	s, out := j.session(t, "y\n")

	if err := s.offerJoin(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "Could not offer to join") || !strings.Contains(got, "likely doesn't trust this program") {
		t.Errorf("output = %q", got)
	}
}
