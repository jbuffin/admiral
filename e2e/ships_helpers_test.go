package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A world's root is under /tmp and kept short: a unix socket path is limited to
// 104 bytes on macOS.

type world struct {
	t       *testing.T
	root    string
	home    string // ADMIRAL_HOME
	userHom string // HOME of Admiral and its ships
	tmuxTmp string // TMUX_TMPDIR
	work    string // the search root; checkouts are directories in it
	rec     string // FAKE_RECORD_DIR
	cue     string // FAKE_CUE
	server  string // FAKE_APP_SERVER for the docks' env, when set
	extra   []string
	hostEnv []string // the host environment baseEnv starts from; nil means the test process's own
	in      *fleetInst
	// cloneRoot is the clone_root of the fleet a station world gets.
	cloneRoot string
	// stationSources are the order sources a station world's config declares.
	stationSources map[string]any
	// pinned is the one server on() reads targets on.
	pinned string
}

// fleetInst is an instance whose environment is explicit, so a restart gets
// the same one.
type fleetInst struct {
	*instance
	env []string
}

func fakeDir(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("fakeharness")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newWorld(t *testing.T) *world {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Fatalf("tmux is required: %v", err)
	}
	root, err := os.MkdirTemp("/tmp", "adm")
	if err != nil {
		t.Fatal(err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root, home: filepath.Join(root, "h"),
		userHom: filepath.Join(root, "u"), tmuxTmp: filepath.Join(root, "t"),
		work: filepath.Join(root, "w"), rec: filepath.Join(root, "r"), cue: filepath.Join(root, "cue")}
	for _, d := range []string{w.userHom, w.tmuxTmp, w.work, w.rec} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.installCommodore()
	leash(t, root)
	t.Cleanup(func() {
		// Registered before any Admiral this world starts, so it runs after they stop.
		killHomeTmux(w.home)
		killTmux(w.defaultSocket())
		w.noTmuxLeft(t)
		_ = os.RemoveAll(root)
	})
	return w
}

// noTmuxLeft fails the test whose world still has a tmux server after its sockets were killed, and kills it:
// once the home is removed nothing can reach the server again. A server on an Admiral socket carries the path in its
// command line; one on the default socket (the setup terminal's) has none, so it is found by asking it.
func (w *world) noTmuxLeft(t *testing.T) {
	// The station socket, and any fleet socket under the home whether or not its file is still there.
	pattern := "(" + tmuxOnPattern(w.sock()) + "|-S " + regexp.QuoteMeta(filepath.Join(w.home, "tmux")+"/") + ")"
	ctx := testCtx(t)
	for {
		out, _ := exec.Command("pgrep", "-f", "--", pattern).Output()
		defaultUp := exec.Command("tmux", "-S", w.defaultSocket(), "list-sessions").Run() == nil
		if len(out) == 0 && !defaultUp {
			return
		}
		select {
		case <-ctx.Done():
			if len(out) > 0 {
				_ = exec.Command("pkill", "-9", "-f", "--", pattern).Run()
				t.Errorf("a tmux server under %s outlived the test and was killed; stop the Admiral that started it before kill-server", w.home)
			}
			if defaultUp {
				killTmux(w.defaultSocket())
				t.Errorf("a tmux server on %s outlived the test and was killed; stop the Admiral that started it before kill-server", w.defaultSocket())
			}
			return
		case <-time.After(pollEvery):
		}
	}
}

// at returns the world with its helpers bound to t. A subtest must use it:
// a helper that fails the parent's t from the subtest's goroutine ends it with
// "subtest may have called FailNow on a parent test" and hides the message.
func (w *world) at(t *testing.T) *world {
	c := *w
	c.t = t
	return &c
}

func (w *world) defaultSocket() string {
	return filepath.Join(w.tmuxTmp, fmt.Sprintf("tmux-%d", os.Getuid()), "default")
}

func (w *world) sock() string { return filepath.Join(w.home, "tmux.sock") }

// baseEnv passes on no ADMIRAL_ variable of the host, only those set here or in extra. Its twin for Playwright is
// cleanEnv in web/e2e/shipEnv.ts; change both together.
func (w *world) baseEnv() []string {
	host := w.hostEnv
	if host == nil {
		host = os.Environ()
	}
	env := []string{}
	for _, kv := range host {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME", "TMUX", "TMUX_PANE", "TMUX_TMPDIR", "XDG_CONFIG_HOME",
			"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "CLAUDE_CODE_PLUGIN_CACHE_DIR", "CLAUDE_CODE_AUTO_COMPACT_WINDOW":
			continue
		}
		if strings.HasPrefix(k, "ADMIRAL_") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "ADMIRAL_HOME="+w.home, "HOME="+w.userHom, "XDG_CONFIG_HOME="+filepath.Join(w.userHom, "xdg"), "TMUX_TMPDIR="+w.tmuxTmp,
		"ADMIRAL_BASE=base", "ADMIRAL_OVER=base")
	env = append(env, fastDelays...)
	return append(env, w.extra...)
}

func (w *world) mustTmux(args ...string) string {
	w.t.Helper()
	out, err := w.tmux(args...)
	if err != nil {
		w.t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return out
}

// sessions lists the tmux session names on Admiral's sockets (none when no
// server runs), without the hidden internal sessions.
func (w *world) sessions() []string {
	out, err := w.tmux("list-sessions", "-F", "#{session_name}")
	names := []string{}
	if err != nil {
		return names
	}
	for _, n := range strings.Split(out, "\n") {
		if n != "" && n != "_admiral" {
			names = append(names, n)
		}
	}
	return names
}

func (w *world) fakeExe(harness string) string { return filepath.Join(fakeDir(w.t), harness) }

func (w *world) harnessEnv() map[string]string {
	env := map[string]string{
		"FAKE_RECORD_DIR": w.rec, "FAKE_CUE": w.cue,
		"FLEET_VAR": "fleet-value", "TILDE_VAR": "~/tilde", "ADMIRAL_OVER": "fleet",
		// The ship contract wins over a fleet env of the same name.
		"ADMIRAL_SHIP": "fleet", "ADMIRAL_REPORT": "fleet", "ADMIRAL_INBOX": "fleet", "ADMIRAL_CREW_DIR": "fleet",
	}
	if w.server != "" {
		env["FAKE_APP_SERVER"] = w.server
	}
	return env
}

func (w *world) dock(harness string, args ...string) map[string]any {
	d := map[string]any{"executable": w.fakeExe(harness), "env": w.harnessEnv()}
	if len(args) > 0 {
		d["args"] = args
	}
	return d
}

// config is the default fleets: work (all three harnesses, with fleet args)
// and home (claude and codex), both searching w.work, plus the fleets the
// refusal scenarios need.
func (w *world) config() string {
	fleets := map[string]any{
		"work": map[string]any{"name": "Work", "color": "#336699", "search_roots": []string{w.work},
			"claude": w.dock("claude", "--fa-claude"), "codex": w.dock("codex", "--fa-codex"),
			"copilot": w.dock("copilot", "--fa-copilot")},
		"home": map[string]any{"name": "Home", "color": "#cc5533", "search_roots": []string{w.work},
			"claude": w.dock("claude"), "codex": w.dock("codex")},
		"claudeonly": map[string]any{"name": "Claude Only", "search_roots": []string{w.work},
			"claude": w.dock("claude")},
		"nosearch": map[string]any{"name": "No Search", "search_roots": []string{},
			"claude": w.dock("claude")},
	}
	b, err := json.Marshal(map[string]any{"version": 1, "fleets": fleets})
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

func (w *world) start() *fleetInst {
	w.t.Helper()
	if _, err := os.Stat(configPath(w.home)); err != nil {
		writeConfig(w.t, w.home, w.config())
	}
	w.in = launchAdmiral(w.t, w.home, "127.0.0.1:0", w.baseEnv())
	return w.in
}

func (w *world) restart() *fleetInst {
	w.t.Helper()
	w.in.Stop()
	w.in = launchAdmiral(w.t, w.home, "127.0.0.1:"+w.in.Port, w.baseEnv())
	return w.in
}

func launchAdmiral(t *testing.T, home, listen string, env []string) *fleetInst {
	t.Helper()
	expectNoMigration(t, home)
	acceptRisks(t, home)
	return startWithRetry(t, listen, func(listen string) (*fleetInst, bool) { return launchAdmiralOnce(t, home, listen, env) })
}

func launchAdmiralOnce(t *testing.T, home, listen string, env []string) (*fleetInst, bool) {
	t.Helper()
	cmd := exec.Command(binaryPath(t), "--listen", listen)
	cmd.Env = append(slices.Clone(env), lanEnv("0")...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start admiral: %v", err)
	}
	holdAdmiral(t, home, cmd)
	in := &instance{Home: home, listen: listen, cmd: cmd, done: make(chan struct{}), stderrBuf: stderr}
	go func() { _ = cmd.Wait(); close(in.done) }()
	t.Cleanup(in.Stop)
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	var got []string
	for len(got) < 2 {
		select {
		case l, ok := <-lines:
			if !ok {
				<-in.done
				if strings.Contains(stderr.String(), "address already in use") {
					return nil, true
				}
				t.Fatalf("admiral exited before printing two URL lines (got %q); stderr: %s", got, stderr.String())
			}
			got = append(got, l)
		case <-testCtx(t).Done():
			hung(t, fmt.Sprintf("admiral printed %d of 2 URL lines before the test run's deadline; stderr: %s", len(got), stderr.String()))
		}
	}
	go func() {
		for range lines {
		}
	}()
	m := localLine.FindStringSubmatch(got[0])
	if m == nil {
		t.Fatalf("first line must be `Admiral is running at http://127.0.0.1:<port>/`, got %q", got[0])
	}
	in.Port = m[1]
	in.LocalURL = "http://127.0.0.1:" + in.Port
	in.LANLine = got[1]
	in.LANPort = lanPortFrom(t, listen, stderr)
	if requireOwned(t, in) {
		return nil, true
	}
	return &fleetInst{instance: in, env: env}, false
}

// checkout makes a git checkout in the search root with a local bare origin and a first commit, since a launch is
// refused for any other directory and a no-skill launch fetches origin.
func (w *world) checkout(name string) string {
	w.t.Helper()
	d := w.plainCheckout(name)
	if w.git(d, "remote") != "" {
		return d
	}
	w.git(d, "remote", "add", "origin", w.bareOrigin(d, name))
	w.git(d, "push", "-q", "origin", "main")
	return d
}

// bareOrigin makes a bare repo for the checkout d, whose first commit d gets on main, and returns its path.
func (w *world) bareOrigin(d, name string) string {
	w.t.Helper()
	bare := filepath.Join(w.root, "bare-"+filepath.Base(filepath.Dir(d))+"-"+name+".git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.git(bare, "init", "-q", "--bare", "-b", "main")
	w.git(d, "checkout", "-q", "-B", "main")
	if err := os.WriteFile(filepath.Join(d, ".gitkeep"), nil, 0o644); err != nil {
		w.t.Fatal(err)
	}
	w.git(d, "add", ".gitkeep")
	w.git(d, "commit", "-q", "-m", "first")
	return bare
}

// plainCheckout is a git checkout with no remote and no commit.
func (w *world) plainCheckout(name string) string {
	w.t.Helper()
	d := filepath.Join(w.work, name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		w.t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(d, ".git")); err != nil {
		w.git(d, "init", "-q")
	}
	return d
}

// installCommodore puts a fake commodore skill where each harness looks
// without any identity variable: under the HOME of Admiral and its ships.
func (w *world) installCommodore() {
	w.t.Helper()
	for _, h := range []string{".claude", ".codex", ".copilot"} {
		d := filepath.Join(w.userHom, h, "skills", "commodore")
		if err := os.MkdirAll(d, 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: commodore\ndescription: a fake skill\n---\n"), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) writeCue(lines ...string) {
	w.t.Helper()
	if err := os.WriteFile(w.cue, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

type shipPos struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type shipJSON struct {
	Session    string   `json:"session"`
	Name       string   `json:"name"`
	Fleet      string   `json:"fleet"`
	FleetName  string   `json:"fleet_name"`
	FleetColor string   `json:"fleet_color"`
	Harness    string   `json:"harness"`
	Dir        string   `json:"dir"`
	Repo       string   `json:"repo"`
	Skill      *string  `json:"skill"`
	Source     string   `json:"source"`
	Via        string   `json:"via"`
	OrderID    string   `json:"order_id"`
	Launched   string   `json:"launched"`
	Status     string   `json:"status"`
	Position   *shipPos `json:"position"`
	PRs        []prJSON `json:"prs"`
	OpenPRs    []string `json:"open_prs"`
	MooredAt   string   `json:"moored_at"`
	PolledAt   string   `json:"polled_at"`
	Stale      bool     `json:"stale"`
	StopSince  string   `json:"stop_since"`
	AutoMerge  bool     `json:"auto_merge"`

	// Drafting is set on a drafting ship whose campaign is not followed yet; DraftingNotice says why a ref it wrote was not.
	Drafting       bool   `json:"drafting"`
	DraftingNotice string `json:"drafting_notice"`
	Seen           bool   `json:"seen"`

	// ExitSignal and StoppedBy are set on an anchored ship: the signal that ended its harness, and why Admiral did (wall_clock:<minutes>).
	ExitSignal *string `json:"exit_signal"`
	StoppedBy  string  `json:"stopped_by"`

	StackReady  bool   `json:"stack_ready"`
	ReadyUpTo   string `json:"ready_up_to"`
	MergeMethod string `json:"merge_method"`

	MergeMethods       []string `json:"merge_methods"`
	MergeMethodDefault string   `json:"merge_method_default"`

	Title   string `json:"title"`
	URL     string `json:"url"`
	Link    string `json:"link"`
	Titling bool   `json:"titling"`
}

type prJSON struct {
	URL       string `json:"url"`
	State     string `json:"state"`
	Review    string `json:"review"`
	Checks    string `json:"checks"`
	Mergeable string `json:"mergeable"`
	Conflicts bool   `json:"conflicts"`
	Ready     bool   `json:"ready"`
	Feedback  int    `json:"feedback"`
	Answer    string `json:"answer"`
	Author    string `json:"author"`
	Reviewing bool   `json:"reviewing"`
	Responded bool   `json:"responded"`
}

// send sends once: a launch or wake that arrives before the host's first tmux read waits for it.
func send(t *testing.T, method, url string, body any) (code int, data string) {
	t.Helper()
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	return sendOnce(t, method, url, b)
}

func sendOnce(t *testing.T, method, url string, body []byte) (int, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client().Do(req.WithContext(testCtx(t)))
	if err != nil {
		failRequest(t, method+" "+url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

// order builds a launch request for a checkout under w.work. It names no
// source, so the server uses the text as sent; a launch that names a source
// must name one that exists (see launchFrom).
func (w *world) order(fleet, harness, repo string, skill map[string]any, text string) map[string]any {
	return map[string]any{"fleet": fleet, "harness": harness, "dir": w.checkout(repo), "skill": skill,
		"order_id": "o-" + repo, "text": text}
}

var commodore = map[string]any{"kind": "commodore"}
var noSkill = map[string]any{"kind": "none"}

func customSkill(name string) map[string]any { return map[string]any{"kind": "skill", "name": name} }

func (w *world) post(req map[string]any) (int, string) {
	w.t.Helper()
	return send(w.t, http.MethodPost, w.in.LocalURL+"/api/ships", req)
}

func (w *world) launch(req map[string]any) shipJSON {
	w.t.Helper()
	code, body := w.post(req)
	if code != http.StatusCreated {
		w.t.Fatalf("POST /api/ships = %d, want 201: %s", code, body)
	}
	return decodeShip(w.t, body)
}

func decodeShip(t *testing.T, raw string) shipJSON {
	t.Helper()
	var s shipJSON
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatalf("launch response is not JSON: %v\n%s", err, raw)
	}
	if s.Session == "" { // tolerate {"ship": {...}}
		var wrap struct {
			Ship shipJSON `json:"ship"`
		}
		_ = json.Unmarshal([]byte(raw), &wrap)
		s = wrap.Ship
	}
	if s.Session == "" {
		t.Fatalf("launch response has no ship: %s", raw)
	}
	return s
}

func decodeShips(t *testing.T, raw string) []shipJSON {
	t.Helper()
	var list []shipJSON
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list
	}
	var wrap struct {
		Ships []shipJSON `json:"ships"`
	}
	if err := json.Unmarshal([]byte(raw), &wrap); err != nil {
		t.Fatalf("ship list is not JSON: %v\n%s", err, raw)
	}
	return wrap.Ships
}

func (in *fleetInst) ships(t *testing.T) []shipJSON {
	t.Helper()
	code, body := send(t, http.MethodGet, in.LocalURL+"/api/ships", nil)
	if code != 200 {
		t.Fatalf("GET /api/ships = %d, want 200: %s", code, body)
	}
	return decodeShips(t, body)
}

func byName(ships []shipJSON) map[string]shipJSON {
	m := map[string]shipJSON{}
	for _, s := range ships {
		m[s.Name] = s
	}
	return m
}

func (in *fleetInst) waitShipsList(t *testing.T, what string, pred func([]shipJSON) bool) []shipJSON {
	t.Helper()
	var got []shipJSON
	eventually(t, "GET /api/ships showing "+what, func() (bool, string) {
		list := in.ships(t)
		if pred(list) {
			got = list
			return true, ""
		}
		return false, fmt.Sprintf("%+v", list)
	})
	return got
}

func waitShipsMsg(t *testing.T, c *websocket.Conn, what string, pred func([]shipJSON) bool) []shipJSON {
	t.Helper()
	ctx := testCtx(t)
	var last string
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			failRequest(t, fmt.Sprintf("the websocket delivering a `ships` message with %s (last ships message: %s)", what, last), err)
		}
		var m struct {
			Type  string     `json:"type"`
			Ships []shipJSON `json:"ships"`
		}
		if json.Unmarshal(data, &m) != nil || m.Type != "ships" {
			continue
		}
		last = string(data)
		if pred(m.Ships) {
			return m.Ships
		}
	}
}

type record struct {
	harness string
	argv    []string
	env     map[string]string
	cwd     string
	name    string
	options string
	dir     string
}

// sessionArgvBase is a Claude Code ship's argv without the `--session-id <uuid>` Admiral puts right after the fleet's own
// args. The pair is stripped only there and only for a uuid, so one after `--` or one that is not a uuid still fails the exact match.
func (r record) sessionArgvBase() []string {
	if len(r.argv) > 2 && r.argv[1] == "--session-id" && uuidRe.MatchString(r.argv[2]) {
		return append([]string{r.argv[0]}, r.argv[3:]...)
	}
	return r.argv
}

// copilotArgvBase is a Copilot ship's argv without the `--session-id <uuid> --ui-server --port <n>` Admiral puts right after the
// fleet's own first arg, all of which must be there.
func (r record) copilotArgvBase(t *testing.T) []string {
	t.Helper()
	if len(r.argv) < 6 || !isObservedSession(r.argv[1:6]) {
		t.Fatalf("copilot argv = %q, want --session-id <uuid> --ui-server --port <n> after the fleet's own args", r.argv)
	}
	return slices.Concat(r.argv[:1], r.argv[6:])
}

// boatArgvBase is a Copilot crew boat's argv without the --session-id and --ui-server Admiral puts right before the prompt.
func (r record) boatArgvBase(t *testing.T) []string {
	t.Helper()
	n := len(r.argv)
	if n < 7 || !isObservedSession(r.argv[n-6:n-1]) {
		t.Fatalf("copilot argv = %q, want --session-id <uuid> --ui-server --port <n> right before the prompt", r.argv)
	}
	return slices.Concat(r.argv[:n-6], r.argv[n-1:])
}

func isObservedSession(f []string) bool {
	port, err := strconv.Atoi(f[4])
	return f[0] == "--session-id" && uuidRe.MatchString(f[1]) && f[2] == "--ui-server" && f[3] == "--port" && err == nil && port > 0 && port <= 65535
}

// codexTUIArgv is a Codex ship's or crew boat's argv past what `admiral codex-pane` puts first: `--remote
// unix://<socket>` when its server came up, `--no-daemon` when it fell back to the plain TUI
// (the fake's app-server exits at once unless FAKE_APP_SERVER=listen).
func (r record) codexTUIArgv() []string {
	if len(r.argv) > 2 && r.argv[0] == "--remote" && strings.HasPrefix(r.argv[1], "unix:///tmp/admiral-") {
		return r.argv[2:]
	}
	if len(r.argv) > 1 && r.argv[0] == "--no-daemon" {
		return r.argv[1:]
	}
	return r.argv
}

func (w *world) waitFile(session, file string) string {
	w.t.Helper()
	p := filepath.Join(w.rec, session, file)
	var got string
	until(w.t, "the fake harness of "+session+" writing "+file, func() bool {
		data, err := os.ReadFile(p)
		got = string(data)
		return err == nil
	})
	return got
}

func (w *world) record(session string) record {
	w.t.Helper()
	w.waitFile(session, "recorded")
	rd := func(f string) string { return w.waitFile(session, f) }
	r := record{harness: strings.TrimSpace(rd("harness")), cwd: strings.TrimSpace(rd("cwd")),
		name: strings.TrimSpace(rd("name")), options: rd("options"), env: map[string]string{},
		dir: filepath.Join(w.rec, session)}
	if raw := rd("argv"); raw != "" {
		r.argv = strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	}
	for _, l := range strings.Split(rd("env"), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			r.env[k] = v
		}
	}
	return r
}
