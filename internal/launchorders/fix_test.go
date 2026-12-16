// The fix route and the fix record in Commodore status, over HTTP against the fake harness.
package launchorders_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launchorders"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
)

type fixRecord struct {
	State    string   `json:"state"`
	Action   string   `json:"action"`
	By       string   `json:"by"`
	Started  string   `json:"started"`
	Finished string   `json:"finished"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Backup   string   `json:"backup"`
	Steps    []string `json:"steps"`
}

type fixDock struct {
	statusDock
	Loose bool       `json:"loose"`
	Path  string     `json:"path"`
	Fix   *fixRecord `json:"fix"`
}

type fixRig struct {
	*cmdrig
	// done gets "fleet/harness" when that dock's fix record is final and its lock released.
	done chan string
}

// newFixRig is newCmdRig with a hook on finished fixes. A request carrying X-Test-Actor is AdmiralBot's.
func newFixRig(t *testing.T, installer func(r *cmdrig) commodore.Installer, dockEnv map[string]string) *fixRig {
	t.Helper()
	r := newCmdRig(t, nil, dockEnv)
	r.srv.Close()
	cm, err := config.Open(r.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cm.Close)
	st, err := state.Open(r.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &fixRig{cmdrig: r, done: make(chan string, 16)}
	svc := &launchorders.Service{Home: r.home, Config: cm, State: st, Ships: func() []ships.Ship { return nil },
		FixDone: func(fleet, harness string) { f.done <- fleet + "/" + harness }, Latest: r.latestKnown}
	if installer != nil {
		svc.Installer = installer(r)
	}
	mux := http.NewServeMux()
	svc.Routes(mux)
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if fleet := req.Header.Get("X-Test-Actor"); fleet != "" {
			req = req.WithContext(actor.WithFleet(req.Context(), fleet))
		}
		mux.ServeHTTP(w, req)
	}))
	t.Cleanup(r.srv.Close)
	return f
}

func (r *fixRig) send(method, path, body, actingFor string) (int, string) {
	r.t.Helper()
	req, err := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if actingFor != "" {
		req.Header.Set("X-Test-Actor", actingFor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func (r *fixRig) fix(fleet, body string) (int, string) {
	r.t.Helper()
	return r.send("POST", "/api/fleets/"+fleet+"/commodore/fix", body, "")
}

// mustStart posts a fix that has to be accepted.
func (r *fixRig) mustStart(body string) string {
	r.t.Helper()
	code, answer := r.fix("work", body)
	if code != http.StatusAccepted {
		r.t.Fatalf("POST fix %s = %d %s, want 202", body, code, answer)
	}
	return answer
}

// finished waits for n docks' fixes to end.
func (r *fixRig) finished(n int) {
	r.t.Helper()
	for range n {
		<-r.done
	}
}

// docks reads a status route, keyed by "fleet/harness".
func (r *fixRig) docks(path string) map[string]fixDock {
	r.t.Helper()
	code, answer := r.send("GET", path, "", "")
	var body struct {
		Docks []fixDock `json:"docks"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(answer), &body) != nil {
		r.t.Fatalf("GET %s = %d %s, want 200 and docks", path, code, answer)
	}
	out := map[string]fixDock{}
	for _, d := range body.Docks {
		out[d.Fleet+"/"+d.Harness] = d
	}
	return out
}

func (r *fixRig) record(harness string) fixRecord {
	r.t.Helper()
	d := r.docks("/api/commodore/status")["work/"+harness]
	if d.Fix == nil {
		r.t.Fatalf("%s dock has no fix record: %+v", harness, d)
	}
	return *d.Fix
}

func (r *fixRig) looseCopy(harness string) string {
	r.t.Helper()
	dir := filepath.Join(r.identity("work", harness), "skills", "commodore")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	writeFile(r.t, filepath.Join(dir, "SKILL.md"), "---\nname: commodore\ndescription: x\n---\n")
	return dir
}

// writesPlugin installs the package at the minimum version, as an install or update that worked does.
func writesPlugin(r *cmdrig) commodore.Installer { return r.installerWriting("3.5.0") }

// gated holds every run until release is closed, announcing each on entered.
type gated struct {
	next    commodore.Installer
	entered chan string
	release chan struct{}
}

func (g *gated) Run(ctx context.Context, dock config.Harness, a commodore.Action) (string, error) {
	g.entered <- dock.Name
	<-g.release
	return g.next.Run(ctx, dock, a)
}

func newGate() *gated { return &gated{entered: make(chan string, 16), release: make(chan struct{})} }

func (g *gated) over(r *cmdrig) commodore.Installer {
	g.next = r.installerWriting("3.5.0")
	return g
}

func rfc3339(t *testing.T, what, v string) {
	t.Helper()
	if _, err := time.Parse(time.RFC3339, v); err != nil {
		t.Errorf("%s = %q, want RFC 3339", what, v)
	}
}

func TestFixStartsEveryDockWithAnIssueAndShowsItRunningThenDone(t *testing.T) {
	gate := newGate()
	r := newFixRig(t, gate.over, nil)
	r.looseCopy("copilot")
	r.installPlugin("codex", "3.1.0")
	r.installPlugin("claude", "3.5.0")

	answer := r.mustStart(`{}`)
	if !strings.Contains(answer, "copilot") || !strings.Contains(answer, "codex") || strings.Contains(answer, "claude") {
		t.Errorf("202 body = %s, want the copilot and codex docks started and not the ok claude dock", answer)
	}
	<-gate.entered
	for _, path := range []string{"/api/commodore/status", "/api/fleets/work/commodore"} {
		docks := r.docks(path)
		for harness, action := range map[string]string{"copilot": "switch", "codex": "update"} {
			f := docks["work/"+harness].Fix
			if f == nil || f.State != "running" || f.Action != action || f.By != "engineer" || f.Finished != "" {
				t.Fatalf("%s: %s fix = %+v, want running %s by engineer", path, harness, f, action)
			}
			rfc3339(t, harness+" started", f.Started)
		}
		if f := docks["work/claude"].Fix; f != nil {
			t.Errorf("%s: the ok dock has a fix: %+v", path, f)
		}
	}
	for key := range r.docks("/api/fleets/work/commodore") {
		if !strings.HasPrefix(key, "work/") {
			t.Errorf("the work fleet's status lists %s", key)
		}
	}

	close(gate.release)
	r.finished(2)

	docks := r.docks("/api/commodore/status")
	for _, harness := range []string{"copilot", "codex"} {
		d := docks["work/"+harness]
		if d.State != "ok" || d.Loose || d.Fix == nil || d.Fix.State != "done" || d.Fix.Code != "" {
			t.Errorf("%s after the fix = %+v fix %+v, want ok, not loose, done", harness, d.statusDock, d.Fix)
			continue
		}
		rfc3339(t, harness+" finished", d.Fix.Finished)
	}
	backup := r.record("copilot").Backup
	if !strings.HasPrefix(backup, filepath.Join(r.home, "commodore-backup", "work-copilot")+string(os.PathSeparator)) {
		t.Errorf("backup = %q, want a folder under $ADMIRAL_HOME/commodore-backup/work-copilot", backup)
	}
	if _, err := os.Stat(filepath.Join(backup, "identity-skills", "commodore", "SKILL.md")); err != nil {
		t.Errorf("the loose copy is not in the backup: %v", err)
	}
}

func TestFixInstallsAMissingDock(t *testing.T) {
	r := newFixRig(t, writesPlugin, nil)

	r.mustStart(`{"harness":"codex"}`)
	r.finished(1)

	if f := r.record("codex"); f.Action != "install" || f.State != "done" {
		t.Errorf("fix = %+v, want a done install", f)
	}
}

func TestFixAskedByAdmiralBotForOneHarnessSaysSoAndLeavesTheOthers(t *testing.T) {
	r := newFixRig(t, writesPlugin, nil)
	loose := r.looseCopy("copilot")
	r.installPlugin("codex", "3.1.0")

	if code, answer := r.send("POST", "/api/fleets/work/commodore/fix", `{"harness":"codex"}`, "work"); code != http.StatusAccepted {
		t.Fatalf("POST fix = %d %s, want 202", code, answer)
	}
	r.finished(1)

	if f := r.record("codex"); f.By != "AdmiralBot" {
		t.Errorf("by = %q, want AdmiralBot", f.By)
	}
	if _, err := os.Stat(loose); err != nil {
		t.Errorf("the copilot loose copy was touched: %v", err)
	}
}

func TestFixWithNothingToFixIsRefused(t *testing.T) {
	r := newFixRig(t, writesPlugin, nil)
	for _, h := range []string{"claude", "codex", "copilot"} {
		r.installPlugin(h, "3.5.0")
	}
	// nobin's only dock has no executable, so there is nothing Admiral can run for it.
	for _, fleet := range []string{"work", "nobin"} {
		code, answer := r.fix(fleet, `{}`)
		if code != http.StatusConflict || !strings.Contains(answer, `"nothing-to-fix"`) {
			t.Errorf("%s: fix = %d %s, want 409 nothing-to-fix", fleet, code, answer)
		}
	}
}

func TestADockBeingFixedIsBusy(t *testing.T) {
	gate := newGate()
	r := newFixRig(t, gate.over, nil)
	r.installPlugin("codex", "3.1.0")
	r.mustStart(`{"harness":"codex"}`)
	<-gate.entered

	if _, answer := r.fix("work", `{"harness":"codex"}`); !strings.Contains(answer, "busy") {
		t.Errorf("a second fix answered %s, want busy for the codex dock", answer)
	}
	if code, body := r.post(map[string]any{"fleet": "work", "harness": "codex", "action": "update"}); code != http.StatusConflict || body["code"] != "busy" {
		t.Errorf("Update while fixing = %d %v, want 409 busy", code, body)
	}

	close(gate.release)
	r.finished(1)
	if len(gate.entered) != 0 {
		t.Errorf("%d more runs started on the busy dock", len(gate.entered))
	}
}

func TestAFailedFixShowsItsCodeAndSteps(t *testing.T) {
	r := newFixRig(t, nil, map[string]string{"FAKE_PLUGIN": "fail"})
	r.installPlugin("codex", "3.1.0")

	r.mustStart(`{"harness":"codex"}`)
	r.finished(1)

	f := r.record("codex")
	if f.State != "failed" || f.Code != "command-failed" || f.Finished == "" {
		t.Fatalf("fix = %+v, want failed command-failed", f)
	}
	in := "`CODEX_HOME='" + r.identity("work", "codex") + "' "
	want := []string{in + "codex plugin marketplace upgrade jbuffinskills`", in + "codex plugin add jasonbuffin@jbuffinskills`"}
	if !slices.Equal(f.Steps, want) {
		t.Errorf("steps = %q, want %q", f.Steps, want)
	}
}

func TestAFixThatRanButLeftCommodoreOutdatedShowsTheCommandAsCode(t *testing.T) {
	r := newFixRig(t, func(r *cmdrig) commodore.Installer { return r.installerWriting("3.2.0") }, nil)
	r.installPlugin("claude", "3.1.0")

	r.mustStart(`{"harness":"claude"}`)
	r.finished(1)

	f := r.record("claude")
	in := "`CLAUDE_CONFIG_DIR='" + r.identity("work", "claude") + "' "
	want := []string{in + "claude plugin marketplace update jbuffinskills`", in + "claude plugin update jasonbuffin@jbuffinskills`"}
	if f.State != "failed" || !slices.Equal(f.Steps, want) {
		t.Errorf("fix = %+v, want failed with the steps %q", f, want)
	}
}

func TestFixUpdatesAPluginBehindTheLatest(t *testing.T) {
	r := newFixRig(t, func(r *cmdrig) commodore.Installer { return r.installerWriting("3.8.1") }, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")

	r.mustStart(`{"harness":"claude"}`)
	r.finished(1)

	if f := r.record("claude"); f.State != "done" || f.Action != "update" {
		t.Errorf("fix = %+v, want a done update", f)
	}
}

func TestAFixThatLeavesThePluginBehindTheLatestFails(t *testing.T) {
	r := newFixRig(t, func(r *cmdrig) commodore.Installer { return &fakeInstaller{} }, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")

	r.mustStart(`{"harness":"claude"}`)
	r.finished(1)

	f := r.record("claude")
	in := "`CLAUDE_CONFIG_DIR='" + r.identity("work", "claude") + "' "
	want := []string{in + "claude plugin marketplace update jbuffinskills`", in + "claude plugin update jasonbuffin@jbuffinskills`"}
	if f.State != "failed" || !slices.Equal(f.Steps, want) {
		t.Errorf("fix = %+v, want failed with the steps %q", f, want)
	}
}

// An install is judged by the minimum version too.
func TestAFixInstallThatLandsBehindTheLatestIsDone(t *testing.T) {
	r := newFixRig(t, func(r *cmdrig) commodore.Installer { return r.installerWriting("3.8.0") }, nil)
	r.knows("3.8.1")

	r.mustStart(`{"harness":"claude"}`)
	r.finished(1)

	if f := r.record("claude"); f.State != "done" || f.Action != "install" {
		t.Errorf("fix = %+v, want a done install", f)
	}
}

// A switch is judged by the minimum version: landing behind the latest is not a failure.
func TestASwitchThatLandsBehindTheLatestIsDone(t *testing.T) {
	r := newFixRig(t, func(r *cmdrig) commodore.Installer { return r.installerWriting("3.8.0") }, nil)
	r.looseCopy("codex")
	r.knows("3.8.1")

	r.mustStart(`{"harness":"codex"}`)
	r.finished(1)

	if f := r.record("codex"); f.State != "done" || f.Action != "switch" {
		t.Errorf("fix = %+v, want a done switch", f)
	}
}

func TestStatusSaysWhichDockIsLooseAndWhereCommodoreLoadsFrom(t *testing.T) {
	r := newFixRig(t, writesPlugin, nil)
	loose := r.looseCopy("copilot")
	r.installPlugin("codex", "3.1.0")
	r.installPlugin("claude", "3.5.0")
	// A plugin with no manifest version is unknown-version without being loose.
	writeFile(t, filepath.Join(r.identity("work", "claude"), "plugins", "cache", "jbuffinskills", "jasonbuffin", "3.5.0", ".claude-plugin", "plugin.json"),
		`{"name":"jasonbuffin","skills":["./skills/engineering/"]}`)

	docks := r.docks("/api/commodore/status")

	if d := docks["work/copilot"]; !d.Loose || d.Path != loose || d.State != "unknown-version" {
		t.Errorf("copilot = loose %v path %q state %q, want loose at %q", d.Loose, d.Path, d.State, loose)
	}
	if d := docks["work/codex"]; d.Loose {
		t.Errorf("the outdated plugin dock is reported loose")
	}
	if d := docks["work/claude"]; d.Loose || d.State != "unknown-version" {
		t.Errorf("claude = loose %v state %q, want unknown-version and not loose", d.Loose, d.State)
	}
}

func TestAnUnreadableVersionIsFixedOnlyByHand(t *testing.T) {
	r := newFixRig(t, writesPlugin, nil)
	r.installPlugin("claude", "3.5.0")
	r.installPlugin("copilot", "3.5.0")
	r.installPlugin("codex", "3.5.0")
	root := filepath.Join(r.identity("work", "codex"), "plugins", "cache", "jbuffinskills", "jasonbuffin", "3.5.0")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"jasonbuffin","skills":["./skills/engineering/"]}`)

	if code, answer := r.fix("work", `{}`); code != http.StatusConflict || !strings.Contains(answer, `"nothing-to-fix"`) {
		t.Errorf("fix of every dock = %d %s, want it skipped: 409 nothing-to-fix", code, answer)
	}
	r.mustStart(`{"harness":"codex"}`)
	r.finished(1)

	f := r.record("codex")
	path := r.docks("/api/commodore/status")["work/codex"].Path
	if f.State != "failed" || f.Code != "unknown-version" {
		t.Fatalf("fix = %+v, want failed unknown-version", f)
	}
	if f.Action != "none" {
		t.Errorf("action = %q, want none: nothing is installed or updated", f.Action)
	}
	if path == "" || !strings.Contains(f.Message, path) || !strings.Contains(f.Message, "its version can't be read") {
		t.Errorf("message = %q (path %q), want it to name the folder and say the version can't be read", f.Message, path)
	}
	steps := strings.Join(f.Steps, "\n")
	if len(f.Steps) != 2 || !strings.Contains(steps, "is the copy you mean to use") || !strings.Contains(steps, "Install") {
		t.Errorf("steps = %q, want the two by-hand steps", f.Steps)
	}
}
