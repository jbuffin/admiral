// The per-rule check scripts, the runner that runs them and the check count history, against fixture git repos.
package checks_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

type result struct {
	stdout, stderr string
	code           int
}

// repoRoot is the worktree these scripts live in, two levels above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..")
}

// env isolates git from the engineer's config and from an enclosing repo's variables.
func env(date string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
}

const midday = "2026-03-01T12:00:00+0000"

func exec1(t *testing.T, dir, date, name string, args ...string) result {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env(date)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := result{stdout: stdout.String(), stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		res.code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return res
}

func git(t *testing.T, dir, date string, args ...string) {
	t.Helper()
	if res := exec1(t, dir, date, "git", args...); res.code != 0 {
		t.Fatalf("git %v: exit %d\n%s", args, res.code, res.stderr)
	}
}

// run runs a script of this worktree with sh, from dir as its working directory.
func run(t *testing.T, dir, script string) result {
	t.Helper()
	return exec1(t, dir, midday, "sh", filepath.Join(repoRoot(t), script))
}

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixtureRepo is a fresh git repo whose files are staged, which is all git grep reads.
func fixtureRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, midday, "init", "-q", "-b", "main")
	for rel, content := range files {
		write(t, dir, rel, content)
	}
	git(t, dir, midday, "add", "-A", "-f")
	return dir
}

// commitAt writes and removes files, then commits them with the given author date.
func commitAt(t *testing.T, dir, date string, files map[string]string, remove ...string) {
	t.Helper()
	for rel, content := range files {
		write(t, dir, rel, content)
	}
	git(t, dir, date, "add", "-A", "-f")
	for _, rel := range remove {
		git(t, dir, date, "rm", "-q", "--", rel)
	}
	git(t, dir, date, "commit", "-q", "-m", "change")
}

type check struct {
	name, hint string
	bad        map[string]string
	want       string
	clean      map[string]string
}

// fixedTimeoutShapes is every way a spec can pass its own deadline: file, content and the line the rule must name.
var fixedTimeoutShapes = []struct {
	path, body string
	line       int
}{
	{"web/e2e/1-assertion.spec.ts", "await page.goto('/');\nawait expect(x).toContainText('x', { timeout: 15_000 });\n", 2},
	{"web/e2e/2-poll.spec.ts", "await expect.poll(async () => y, { timeout: 60_000, intervals: [500, 1000, 2000] }).toContain('p');\n", 1},
	{"web/e2e/3-poll-tail.ts", "await expect.poll(async () => {\n  return 1;\n}, { timeout: 30_000 }).toBe(1);\n", 3},
	{"web/e2e/4-set-timeout.spec.ts", "test('a', async () => {\n  test.setTimeout(120_000);\n});\n", 2},
	{"web/e2e/5-variable.spec.ts", "const wait = 5000;\nawait expect(x).toBeVisible({ timeout: wait });\n", 2},
	{"web/e2e/6-slow.spec.ts", "test('a', async () => {\n  test.slow();\n});\n", 2},
	{"web/e2e/7-multiline.spec.ts", "await expect(x).toBeVisible({\n  timeout: 5_000,\n});\n", 2},
	{"web/e2e/8-wait-for.spec.ts", "await loc.waitFor({ state: 'visible', timeout: 5_000 });\n", 1},
	{"web/e2e/9-test-info.spec.ts", "test('a', async ({}, testInfo) => {\n  testInfo.setTimeout(60_000);\n});\n", 2},
	{"web/e2e/10-info-call.spec.ts", "test('a', async () => {\n  test.info().setTimeout(60_000);\n});\n", 2},
	{"web/e2e/11-info-slow.spec.ts", "test('a', async ({}, testInfo) => {\n  testInfo.slow();\n});\n", 2},
	{"web/e2e/12-describe-slow.spec.ts", "test.describe('g', () => {\n  test.describe.slow();\n});\n", 2},
	{"web/e2e/13-page-default.spec.ts", "await page.goto('/');\npage.setDefaultTimeout(30_000);\n", 2},
	{"web/e2e/14-context-default.spec.ts", "await page.goto('/');\ncontext.setDefaultTimeout(30_000);\n", 2},
	{"web/e2e/15-nav-default.spec.ts", "await page.goto('/');\npage.setDefaultNavigationTimeout(30_000);\n", 2},
	{"web/e2e/16-action-use.spec.ts", "import { test } from './fixtures';\ntest.use({ actionTimeout: 15_000 });\n", 2},
	{"web/e2e/17-nav-use.spec.ts", "import { test } from './fixtures';\ntest.use({ navigationTimeout: 15_000 });\n", 2},
	{"web/e2e/18-shorthand.spec.ts", "const timeout = 60_000;\nawait expect(x).toBeVisible({ timeout });\n", 2},
	{"web/e2e/19-configure.spec.ts", "test.describe.configure({ timeout });\n", 1},
	{"web/e2e/20-space-colon.spec.ts", "await expect(x).toBeVisible({ timeout : 5_000 });\n", 1},
	{"web/e2e/21-quoted.spec.ts", "await expect(x).toBeVisible({ 'timeout': 5_000 });\n", 1},
}

func fixedTimeoutBad() map[string]string {
	files := map[string]string{}
	for _, sh := range fixedTimeoutShapes {
		files[sh.path] = sh.body
	}
	return files
}

// executableWriteShapes is one call per shape test-executable-write must flag. The modes are split so the rule passes this file.
var executableWriteShapes = []string{
	"os.WriteFile(p, b, 0o7" + "55)",
	"os.WriteFile(p, b, 07" + "55)",
	"os.WriteFile(p, []byte(s), 0o7" + "00)",
	"os.WriteFile(p, b, 0o5" + "00)",
	"os.WriteFile(p, b, 0o6" + "10)",
	"os.WriteFile(p, b, 0o6" + "01)",
	"os.WriteFile(p, b, os.FileMode(0o7" + "55))",
	"os.WriteFile(p, b, os.Mode" + "Perm)",
	"os.WriteFile(p, b, fs.Mode" + "Perm)",
	"os.OpenFile(p, os.O_CREATE, 0o7" + "00)",
	"os.OpenFile(p, os.O_CREATE, 07" + "55)",
	"os.Chmod(filepath.Join(dir, \"gh\"), 0o7" + "55)",
	"os.Chmod(p, 07" + "77)",
}

// executableWriteBad puts each shape in its own file, in packages across the repo.
func executableWriteBad() map[string]string {
	files := map[string]string{}
	for i, call := range executableWriteShapes {
		dir := []string{"cmd", "e2e", "internal/ships", "internal/probes"}[i%4]
		files[fmt.Sprintf("%s/s%02d_test.go", dir, i+1)] = "package a\n\nvar _ = " + call + "\n"
	}
	// A helper package that tests import writes its fakes in a plain .go file.
	files["internal/fakes/fakes.go"] = "package fakes\n\nvar _ = os.WriteFile(p, b, 0o7" + "00)\n\nfunc New(t testing.TB) {}\n\nimport \"testing\"\n"
	return files
}

// executableWriteClean holds what test-executable-write must leave alone.
var executableWriteClean = map[string]string{
	"internal/a/a_test.go": strings.Join([]string{
		"package a",
		"var _ = os.WriteFile(p, b, 0o644)",
		"var _ = os.WriteFile(p, b, 0600)",
		"var _, _ = os.OpenFile(p, os.O_WRONLY, 0)",
		"var _ = os.Chmod(p, 0)",
		"var _ = os.Chmod(p, 0o200)",
		"var _ = os.MkdirAll(d, 0o755)",
		"var _ = testexe.ChmodDir(d, 0o755)",
		"",
	}, "\n"),
	"internal/a/a.go": "package a\n\nvar _ = os.WriteFile(p, b, 0o7" + "55)\n",
}

func TestExecutableWriteNamesEveryShape(t *testing.T) {
	bad := executableWriteBad()
	res := run(t, fixtureRepo(t, bad), "scripts/checks/test-executable-write.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for path := range bad {
		if !strings.Contains(res.stderr, path+":3:") {
			t.Errorf("stderr lacks %s:3:\n%s", path, res.stderr)
		}
	}
}

// respawnKillShapes is one line per shape respawn-kill must flag. The command names are split so the rule passes this file.
var respawnKillShapes = []struct{ path, line string }{
	{"internal/a/a.go", "var args = []string{\"respawn-" + "pane\", \"-k\", \"-t\", target}"},
	{"internal/ships/s01_test.go", "var _ = run(\"respawn-" + "pane\", \"-k\", \"-t\", \"alpha\", \"cat\")"},
	{"internal/ships/s02_test.go", "var _ = [][]string{{\"respawn-" + "pane\", \"-k\", \"-t\", r.pane, \"exit 1\"}}"},
	{"e2e/s03_test.go", "var _ = exec.Command(tmux, \"-S\", sock, \"respawn-" + "pane\", \"-k\", \"-t\", \"=s:0\")"},
	{"internal/a/b.go", "var _ = run(\"respawn-" + "pane\", \"-t\", target, \"-k\")"},
	{"internal/a/c.go", "var _ = run(\"respawn-" + "window\", \"-k\", \"-t\", target)"},
	{"internal/a/s04_test.go", "var _ = sh(\"tmux respawn-" + "pane -k -t x cat\")"},
	{"internal/a/s05_test.go", "var _ = sh(\"tmux respawn-" + "window -t x -k cat\")"},
	{"internal/a/s06_test.go", "var _ = sh(`tmux respawn-" + "pane -t \"$1\" -k cat`)"},
	{"internal/a/s07_test.go", "var _ = sh(\"tmux respawn-" + "pane -t \\\"$pane\\\" -k cat\")"},
}

func respawnKillBad() map[string]string {
	files := map[string]string{}
	for _, sh := range respawnKillShapes {
		files[sh.path] = "package a\n\n" + sh.line + "\n"
	}
	return files
}

// respawnKillClean holds what respawn-kill must leave alone: the allowed files, and respawns that kill nothing.
var respawnKillClean = func() map[string]string {
	kill := "package a\n\nvar _ = run(\"respawn-" + "pane\", \"-k\", \"-t\", target)\n"
	return map[string]string{
		"internal/sessionhost/paneenv.go":          kill,
		"internal/sessionhost/tmuxtest/respawn.go": kill,
		"internal/cli/guard_tmux.go":               kill,
		"internal/cli/guard_runners_test.go":       kill,
		"internal/a/a_test.go": strings.Join([]string{
			"package a",
			"var _ = run(\"respawn-pane\", \"-t\", target, \"cat\")",
			"var _ = `*\" respawn-pane \"*)`",
			"var _ = []string{\"new-window\", \"respawn-pane\", \"kill-session\"}",
			"var _ = `new-session new-window respawn-pane respawn-window`",
			"",
		}, "\n"),
		"web/notes.txt": "tmux respawn-" + "pane -k\n",
	}
}()

func TestRespawnKillNamesEveryShape(t *testing.T) {
	bad := respawnKillBad()
	res := run(t, fixtureRepo(t, bad), "scripts/checks/respawn-kill.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for path := range bad {
		if !strings.Contains(res.stderr, path+":3:") {
			t.Errorf("stderr lacks %s:3:\n%s", path, res.stderr)
		}
	}
}

func TestRespawnKillPassesOnTheTree(t *testing.T) {
	res := run(t, repoRoot(t), "scripts/checks/respawn-kill.sh")
	if res.code != 0 || res.stdout+res.stderr != "" {
		t.Errorf("exit %d, want 0 and no output\n%s%s", res.code, res.stdout, res.stderr)
	}
}

var checkCases = []check{
	{
		name: "unit-test-sleep",
		hint: "wait on a channel, a gate or an injected clock, not time.Sleep (docs/agents/testing.md); lower scripts/checks/unit-test-sleep.baseline when a count drops",
		bad: map[string]string{
			"scripts/checks/unit-test-sleep.baseline": "internal/a/a_test.go 1\n",
			"internal/a/a_test.go":                    "time.Sleep(1)\ntime.Sleep(2)\n",
		},
		want: "internal/a/a_test.go: 2 time.Sleep, 1 allowed",
		clean: map[string]string{
			"scripts/checks/unit-test-sleep.baseline": "internal/a/a_test.go 1\n",
			"internal/a/a_test.go":                    "time.Sleep(1)\n",
			"internal/a/a.go":                         "time.Sleep(1)\n", // not a test
			"e2e/b_test.go":                           "time.Sleep(1)\n", // e2e has its own checks
			"internal/c/c_test.go":                    "clock.Sleep(1)\n",
		},
	},
	{
		name: "issue-number-in-comment",
		hint: "issue numbers belong in the commit or PR, not a comment",
		bad:  map[string]string{"web/src/a.ts": "// ok\n// fixes #" + "12\n"},
		want: "web/src/a.ts:2:",
		clean: map[string]string{"web/src/a.ts": strings.Join([]string{
			"// see https://x.test/page#" + "12", // after a slash
			"// &#" + "39;",                      // after an ampersand
			"// a#" + "12",                       // after a letter
			"// see #" + "12a",                   // no word end
			"",
		}, "\n")},
	},
	{
		name:  "playwright-fixed-wait",
		hint:  "wait for what the page shows, not a fixed time",
		bad:   map[string]string{"web/e2e/a.spec.ts": "await page.goto('/');\nawait page.waitForTimeout(500);\n"},
		want:  "web/e2e/a.spec.ts:2:",
		clean: map[string]string{"web/e2e/a.spec.ts": "await page.goto('/');\n", "web/src/x.ts": "page.waitForTimeout(500);\n"},
	},
	{
		name: "playwright-fixed-timeout",
		hint: "rely on the test's one deadline; fix what shows progress late instead of raising a wait",
		bad:  fixedTimeoutBad(),
		want: "web/e2e/1-assertion.spec.ts:2:",
		clean: map[string]string{
			"web/e2e/fixtures.ts": strings.Join([]string{
				"await new Promise((r) => setTimeout(r, 100));",
				"const hard = setTimeout(() => proc.kill('SIGKILL'), 3000);",
				"clearTimeout(hard);",
				"ADMIRAL_TAILSCALE_SERVE_TIMEOUT: '2s',",
				"// Close the test's pages so whatever it awaits fails now, not at its timeout.",
				"throw new Error('gave up at the timeout');",
				"const timeout = deadline - now;",
				"await sleep(timeout);",
				"",
			}, "\n"),
			"web/src/x.ts": "await expect(x).toBeVisible({ timeout: 15_000 });\ntest.setTimeout(1000);\ntest.slow();\n",
		},
	},
	{
		name: "playwright-own-browser",
		hint: "import test from ./fixtures, which silences the browser's audio, and open pages through it",
		bad:  map[string]string{"web/e2e/a.spec.ts": "// ok\nimport { test } from '@playwright/test';\n"},
		want: "web/e2e/a.spec.ts:2:",
		clean: map[string]string{
			"web/e2e/fixtures.ts": "import { test as base, webkit } from '@playwright/test';\nawait webkit.launch();\n",
			"web/e2e/a.spec.ts":   "import { test } from './fixtures';\n",
		},
	},
	{
		name: "fake-reserves-name",
		hint: "mkdir the ship's $ADMIRAL_HOME/checkouts/$sess before recording under its name, or a later ship that takes the name finds these markers",
		bad: map[string]string{"e2e/fakeharness/fake.sh": "# mkdir -p \"$ADMIRAL_HOME/checkouts/$sess\"\n" +
			"d=\"$FAKE_RECORD_DIR/$sess\"\n" +
			"mkdir -p \"$ADMIRAL_HOME/checkouts/$sess\"\n"},
		want:  "e2e/fakeharness/fake.sh:2:",
		clean: map[string]string{"e2e/fakeharness/fake.sh": "(umask 077; mkdir -p \"$ADMIRAL_HOME/checkouts/$sess\")\nd=\"$FAKE_RECORD_DIR/$sess\"\n"},
	},
	{
		name:  "playwright-webkit-floor",
		hint:  "keep @playwright/test at 1.64.1 or newer; older Linux WebKit builds crash their network process (libsoup use-after-free)",
		bad:   map[string]string{"web/package.json": "{\n  \"devDependencies\": {\n    \"@playwright/test\": \"1.63.0\"\n  }\n}\n"},
		want:  "web/package.json:3:",
		clean: map[string]string{"web/package.json": "{\n  \"devDependencies\": {\n    \"@playwright/test\": \"1.64.1\"\n  }\n}\n"},
	},
	{
		name: "playwright-image-version",
		hint: "make the Playwright image tag match @playwright/test in web/package.json (1.64.1); the image holds only its own version's browsers",
		bad: map[string]string{
			"web/package.json":        "{\n  \"devDependencies\": {\n    \"@playwright/test\": \"1.64.1\"\n  }\n}\n",
			".github/workflows/a.yml": "container:\n  image: mcr.microsoft.com/playwright:v1.64.10-noble\n",
		},
		want: ".github/workflows/a.yml:2:",
		clean: map[string]string{
			"web/package.json":        "{\n  \"devDependencies\": {\n    \"@playwright/test\": \"1.64.1\"\n  }\n}\n",
			".github/workflows/a.yml": "# not mcr.microsoft.com/playwright:v1.0.0-noble\ncontainer:\n  image: mcr.microsoft.com/playwright:v1.64.1-noble\n",
		},
	},
	{
		name:  "e2e-whole-second-sleep",
		hint:  "poll for the change instead of sleeping whole seconds",
		bad:   map[string]string{"e2e/a_test.go": "package e2e\n\nfunc f() { time.Sleep(2 * time.Second) }\n"},
		want:  "e2e/a_test.go:3:",
		clean: map[string]string{"e2e/a_test.go": "package e2e\n\nfunc f() { time.Sleep(50 * time.Millisecond) }\n", "internal/x.go": "package x\n\nfunc f() { time.Sleep(time.Second) }\n"},
	},
	{
		name:  "test-executable-write",
		hint:  "write an executable fake with testexe.Write (internal/testexe) and chmod a directory with testexe.ChmodDir; an in-process write fd makes the exec fail with text file busy on Linux",
		bad:   executableWriteBad(),
		want:  "cmd/s01_test.go:3:",
		clean: executableWriteClean,
	},
	{
		name: "e2e-own-clock",
		hint: "wait with eventually or until on the test run's one deadline, not a clock of the test's own",
		bad:  map[string]string{"e2e/a_test.go": "package e2e\n\nfunc f() { deadline := time.Now().Add(5 * time.Second) }\n"},
		want: "e2e/a_test.go:3:",
		clean: map[string]string{
			"e2e/a_test.go": ownClockClean,
			"internal/x.go": strings.Join(ownClockBad, "\n") + "\n",
		},
	},
	{
		name: "closed-test-server",
		hint: "for an offline address use testnet.DroppedURL (internal/testnet), not a closed httptest.Server: another test can take its freed port",
		bad:  map[string]string{"internal/a_test.go": "package a\n\nfunc f() {\n\tsrv := httptest.NewServer(h)\n\tsrv.Close()\n}\n"},
		want: "internal/a_test.go:4:",
		clean: map[string]string{
			"internal/a_test.go": "package a\n\nfunc f() {\n\tsrv := httptest.NewServer(h)\n\tt.Cleanup(srv.Close)\n\tother.Close()\n}\n",
			"internal/b.go":      "package b\n\nfunc f() {\n\tsrv := httptest.NewServer(h)\n\tsrv.Close()\n}\n",
		},
	},
	{
		name: "install-scripts",
		hint: "read each package's install script below, then add it to the list in scripts/checks/install-scripts.sh",
		bad:  map[string]string{"web/package-lock.json": lockWith("node_modules/esbuild", "node_modules/evil")},
		want: "node_modules/evil",
		clean: map[string]string{"web/package-lock.json": lockWith("node_modules/esbuild", "node_modules/fsevents",
			"node_modules/vite/node_modules/fsevents")},
	},
	{
		name:  "workflow-cancel-in-progress",
		hint:  "let supersede.yml cancel older runs; cancel-in-progress can cancel one of two runs for the same commit, which leaves the PR red",
		bad:   map[string]string{".github/workflows/a.yml": "concurrency:\n  cancel-in-progress: ${{ github.event_name == 'pull_request' }}\n"},
		want:  ".github/workflows/a.yml:2:",
		clean: map[string]string{".github/workflows/a.yml": "# no cancel-in-progress: true here\nconcurrency:\n  cancel-in-progress: false\n"},
	},
	{
		name: "gofmt",
		hint: "run gofmt -w on these files",
		bad:  map[string]string{"internal/a b.go": "package a\n\nfunc f( ) {}\n"},
		want: "internal/a b.go",
		clean: map[string]string{
			"internal/a.go": "package a\n\nfunc f() {}\n",
			"web/notes.txt": "func f( ) {}\n",
		},
	},
	{
		name: "e2e-host-env",
		hint: "build a child's environment with baseEnv, hermeticEnv or cleanEnv, which drop the host's ADMIRAL_* variables",
		bad:  map[string]string{"e2e/a_test.go": "package e2e\n\nfunc f() { cmd.Env = append(os.Environ(), \"A=1\") }\n"},
		want: "e2e/a_test.go:3:",
		clean: map[string]string{
			"e2e/a_test.go":   "package e2e\n\nfunc f() { cmd.Env = append(w.baseEnv(), \"PATH=\"+os.Getenv(\"PATH\")) }\n",
			"internal/x.go":   "package x\n\nfunc f() { cmd.Env = os.Environ() }\n",
			"web/src/x.ts":    "const env = { ...process.env };\n",
			"web/e2e/a.ts":    "const PATH = `${dir}:${process.env.PATH ?? ''}`;\nconst ci = process.env.CI;\nconst env = { ...cleanEnv(), ...LIVE_ENV };\n",
			"web/e2e/half.ts": "const limit = Number(process.env.ADMIRAL_E2E_HALF_TIMEOUT_MS) || 1;\n",
		},
	},
	{
		name:  "respawn-kill",
		hint:  "end the pane's program before respawning it (respawnIsolated, or tmuxtest.Respawn in a test): a respawn that kills it can hang the tmux server",
		bad:   respawnKillBad(),
		want:  "internal/a/a.go:3:",
		clean: respawnKillClean,
	},
	{
		name:  "fifo-read",
		hint:  "hold the FIFO with os.OpenFile(x, os.O_RDWR, 0) before its writer starts and read from that handle: macOS can leave a reader asleep in open",
		bad:   fifoReadBad(),
		want:  "internal/sessionhost/ran_test.go:6:",
		clean: fifoReadClean,
	},
}

// The calls fifo-read looks for, split so the rule passes this file.
const (
	makeFIFO    = "mkfi" + "fo("
	syscallFIFO = "syscall.Mkfi" + "fo("
	execFIFO    = "exec.Command(\"mkfi" + "fo\", "
	readFile    = "os.Read" + "File("
	openFile    = "os.Op" + "en("
)

// fifoReadShapes is every way a test can wait in open on its own FIFO, with the lines of the reads the rule must name.
var fifoReadShapes = []struct {
	path  string
	body  []string
	lines []int
}{
	{"internal/sessionhost/ran_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\tif err := " + makeFIFO + "ran, 0o600); err != nil {",
		"\t}",
		"\tif got, err := " + readFile + "ran); err != nil || string(got) != \"ran\\n\" {",
		"\t}",
		"}",
	}, []int{6}},
	{"internal/sessionhost/arrived_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\tfor _, p := range []string{arrived, release} {",
		"\t\tif err := " + makeFIFO + "p, 0o600); err != nil {",
		"\t\t}",
		"\t}",
		"\tgo func() {",
		"\t\t_, _ = " + readFile + "arrived)",
		"\t}()",
		"}",
	}, []int{9}},
	{"internal/capabilities/open_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\tif err := " + makeFIFO + "fifo, 0o600); errors.Is(err, errors.ErrUnsupported) {",
		"\t}",
		"\tgo func() {",
		"\t\tr, err := " + openFile + "fifo)",
		"\t}()",
		"}",
	}, []int{7}},
	{"internal/a/syscall_read_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\tif err := " + syscallFIFO + "running, 0o600); err != nil {",
		"\t}",
		"\t_, _ = " + readFile + "running)",
		"}",
	}, []int{6}},
	{"e2e/syscall_open_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\t_ = " + syscallFIFO + "gate, 0o600)",
		"\tr, _ := " + openFile + "gate)",
		"}",
	}, []int{5}},
	{"internal/a/loop_later_test.go", []string{
		"package a",
		"",
		"func f() {",
		"\tfor _, p := range []string{first, second, third} {",
		"\t\t_ = " + syscallFIFO + "p, 0o600)",
		"\t}",
		"\tr, _ := " + openFile + "second)",
		"\t_, _ = " + readFile + "third)",
		"}",
	}, []int{7, 8}},
	{"internal/shipconv/exec_test.go", []string{
		"package a",
		"",
		"func rig() {",
		"\tif out, err := " + execFIFO + "pipe).CombinedOutput(); err != nil {",
		"\t}",
		"}",
		"",
		"func f() {",
		"\tb, err := " + readFile + "pipe)",
		"}",
	}, []int{9}},
}

func fifoReadBad() map[string]string {
	files := map[string]string{}
	for _, sh := range fifoReadShapes {
		files[sh.path] = strings.Join(sh.body, "\n") + "\n"
	}
	return files
}

// fifoReadClean holds what fifo-read must leave alone.
var fifoReadClean = map[string]string{
	"internal/a/held_test.go": strings.Join([]string{
		"package a",
		"",
		"func f() {",
		"\t_ = " + makeFIFO + "ran, 0o600)",
		"\tr, _ := os.OpenFile(ran, os.O_RDWR, 0)",
		"}",
		"",
	}, "\n"),
	"internal/a/readonly_test.go": strings.Join([]string{
		"package a",
		"",
		"func f() {",
		"\t_ = " + syscallFIFO + "fifo, 0o600)",
		"\thold, _ := os.OpenFile(fifo, os.O_RDWR, 0)",
		"\tr, _ := os.OpenFile(fifo, os.O_RDONLY, 0)",
		"}",
		"",
	}, "\n"),
	"internal/a/exec_held_test.go": strings.Join([]string{
		"package a",
		"",
		"func f() {",
		"\t_ = " + execFIFO + "pipe).Run()",
		"\tr, _ := os.OpenFile(pipe, os.O_RDWR, 0)",
		"}",
		"",
	}, "\n"),
	"internal/a/other_file_test.go": strings.Join([]string{
		"package a",
		"",
		"func f() {",
		"\t_ = " + makeFIFO + "ran, 0o600)",
		"\t_, _ = " + readFile + "filepath.Join(dir, \"respawn\"))",
		"\t_, _ = " + readFile + "ranLog)",
		"\t_, _ = " + openFile + "ran2)",
		"}",
		"",
	}, "\n"),
	"internal/a/other_loop_test.go": strings.Join([]string{
		"package a",
		"",
		"func f() {",
		"\tfor _, s := range []string{out, log} {",
		"\t\t_ = os.Remove(s)",
		"\t}",
		"\tfor _, p := range []string{arrived, release} {",
		"\t\t_ = " + makeFIFO + "p, 0o600)",
		"\t}",
		"\t_, _ = " + readFile + "out)",
		"\t_, _ = " + openFile + "log)",
		"}",
		"",
	}, "\n"),
	// ran is a FIFO in the files above, and an ordinary file here.
	"internal/a/plain_test.go": "package a\n\nfunc f() { _, _ = " + readFile + "ran) }\n",
	"internal/a/a.go":          "package a\n\nfunc f() {\n\t_ = " + makeFIFO + "ran, 0o600)\n\t_, _ = " + readFile + "ran)\n}\n",
}

func TestFifoReadNamesEveryShape(t *testing.T) {
	res := run(t, fixtureRepo(t, fifoReadBad()), "scripts/checks/fifo-read.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for _, sh := range fifoReadShapes {
		for _, line := range sh.lines {
			if hit := fmt.Sprintf("%s:%d:", sh.path, line); !strings.Contains(res.stderr, hit) {
				t.Errorf("stderr lacks %q:\n%s", hit, res.stderr)
			}
		}
	}
}

func TestFifoReadPassesOnTheTree(t *testing.T) {
	res := run(t, repoRoot(t), "scripts/checks/fifo-read.sh")
	if res.code != 0 || res.stdout+res.stderr != "" {
		t.Errorf("exit %d, want 0 and no output\n%s%s", res.code, res.stdout, res.stderr)
	}
}

// lockWith is a lock file whose listed packages run an install script and one more does not.
func lockWith(withScript ...string) string {
	pkgs := []string{`"": {"name": "web"}`, `"node_modules/plain": {"version": "1.0.0"}`}
	for _, p := range withScript {
		pkgs = append(pkgs, fmt.Sprintf(`%q: {"hasInstallScript": true}`, p))
	}
	return "{\"packages\": {" + strings.Join(pkgs, ", ") + "}}\n"
}

// ownClockBad is one line per shape e2e-own-clock must flag in an e2e Go file.
var ownClockBad = []string{
	"deadline := time.Now().Add(5 * time.Second)",
	"deadline = time.Now().Add(5 * time.Second)",
	"for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {",
	"end := time.Now().Add(time.Minute)",
	"for time.Now().Before(limit) {",
	"if time.Now().After(limit) {",
	"ctx, cancel := context.WithTimeout(ctx, 5*time.Second)",
	"ctx, cancel := context.WithDeadline(ctx, limit)",
	"case <-time.After(5 * time.Second):",
	"t := time.NewTimer(5 * time.Second)",
	"time.AfterFunc(5*time.Second, stop)",
	"c := &http.Client{Transport: noProxy(), Timeout: 2 * time.Second}",
	"c, err := net.DialTimeout(\"tcp\", addr, time.Second)",
	"cmd.WaitDelay = 500 * time.Millisecond",
	"if deadline++; deadline > 300 {",
	"if attempt == 8 {",
}

// ownClockClean holds what the rule must leave alone in an e2e Go file.
var ownClockClean = strings.Join([]string{
	"package e2e",
	"",
	"func f() {",
	"\tstamp := time.Now().Add(-time.Hour)",
	"\tcreatedAt := time.Now().Add(time.Minute)",
	"\teventually(t, \"it shows\", func() (bool, string) { time.Sleep(50 * time.Millisecond); return ok, last })",
	"\tctx := testCtx(t)",
	"\tif time.Since(start) > 5*time.Second {",
	"\tenv = append(env, \"ADMIRAL_CALL_TIMEOUT=\"+shortCall)",
	"\tc := &http.Client{Transport: noProxy()}",
	"}",
	"",
}, "\n")

func TestE2EOwnClockFailsOnEachShape(t *testing.T) {
	for _, line := range ownClockBad {
		t.Run(line, func(t *testing.T) {
			dir := fixtureRepo(t, map[string]string{"e2e/z_test.go": "package e2e\n\n" + line + "\n"})
			res := run(t, dir, "scripts/checks/e2e-own-clock.sh")
			if res.code != 1 {
				t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
			}
			if !strings.Contains(res.stderr, "e2e/z_test.go:3:") {
				t.Errorf("stderr lacks the hit e2e/z_test.go:3:\n%s", res.stderr)
			}
		})
	}
}

func TestE2EOwnClockLeavesThePlumbingFilesAlone(t *testing.T) {
	body := "package e2e\n\n" + strings.Join(ownClockBad, "\n") + "\n"
	dir := fixtureRepo(t, map[string]string{
		"e2e/deadline_test.go":      body,
		"e2e/harness_test.go":       body,
		"e2e/harness_ports_test.go": body,
	})
	res := run(t, dir, "scripts/checks/e2e-own-clock.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestE2EOwnClockAllowsItsListedExceptions(t *testing.T) {
	dir := fixtureRepo(t, map[string]string{
		"e2e/push_follow_test.go":   "package e2e\n\nfunc f() {\n\tctx, cancel := context.WithTimeout(context.Background(), hold)\n}\n",
		"e2e/ships_helpers_test.go": "package e2e\n\nfunc f() {\n\t\tcase <-time.After(pollEvery):\n}\n",
	})
	res := run(t, dir, "scripts/checks/e2e-own-clock.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestE2EOwnClockExceptionsAreOneFileAndOneLineOnly(t *testing.T) {
	dir := fixtureRepo(t, map[string]string{
		// the listed line in another file, and another shape in the listed file
		"e2e/other_test.go":       "package e2e\n\nfunc f() {\n\tctx, cancel := context.WithTimeout(context.Background(), hold)\n}\n",
		"e2e/push_follow_test.go": "package e2e\n\nfunc f() {\n\tctx, cancel := context.WithTimeout(context.Background(), hold)\n\tdeadline := time.Now().Add(time.Second)\n}\n",
	})
	res := run(t, dir, "scripts/checks/e2e-own-clock.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for _, want := range []string{"e2e/other_test.go:4:", "e2e/push_follow_test.go:5:"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks the hit %q:\n%s", want, res.stderr)
		}
	}
	if strings.Contains(res.stderr, "e2e/push_follow_test.go:4:") {
		t.Errorf("stderr flags the excepted line:\n%s", res.stderr)
	}
}

func TestE2EOwnClockPassesOnTheTree(t *testing.T) {
	res := run(t, repoRoot(t), "scripts/checks/e2e-own-clock.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestCheckFailsOnABreak(t *testing.T) {
	for _, c := range checkCases {
		t.Run(c.name, func(t *testing.T) {
			res := run(t, fixtureRepo(t, c.bad), "scripts/checks/"+c.name+".sh")
			if res.code != 1 {
				t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
			}
			if first, _, _ := strings.Cut(res.stderr, "\n"); first != c.name+": "+c.hint {
				t.Errorf("first stderr line %q, want %q", first, c.name+": "+c.hint)
			}
			if !strings.Contains(res.stderr, c.want) {
				t.Errorf("stderr lacks the hit %q:\n%s", c.want, res.stderr)
			}
		})
	}
}

func TestCheckPassesQuietlyOnNearMisses(t *testing.T) {
	for _, c := range checkCases {
		t.Run(c.name, func(t *testing.T) {
			res := run(t, fixtureRepo(t, c.clean), "scripts/checks/"+c.name+".sh")
			if res.code != 0 || res.stdout != "" || res.stderr != "" {
				t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
			}
		})
	}
}

func TestPlaywrightFixedTimeoutNamesEveryShape(t *testing.T) {
	res := run(t, fixtureRepo(t, fixedTimeoutBad()), "scripts/checks/playwright-fixed-timeout.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for _, sh := range fixedTimeoutShapes {
		hit := fmt.Sprintf("%s:%d:", sh.path, sh.line)
		if !strings.Contains(res.stderr, hit) {
			t.Errorf("stderr lacks %q:\n%s", hit, res.stderr)
		}
	}
}

func TestCheckOutsideAGitRepoFailsLoudly(t *testing.T) {
	for _, c := range checkCases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.Command("sh", filepath.Join(repoRoot(t), "scripts/checks/"+c.name+".sh"))
			cmd.Dir = dir
			cmd.Env = append(env(midday), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
			var stderr strings.Builder
			cmd.Stderr = &stderr
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
				t.Fatalf("got %v, want exit 2", err)
			}
			if stderr.Len() == 0 {
				t.Error("no git message on stderr")
			}
		})
	}
}

// runnerRepo is a fixture holding this worktree's runner and checks, so the real files are tested.
func runnerRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := fixtureRepo(t, files)
	root := repoRoot(t)
	scripts, err := filepath.Glob(filepath.Join(root, "scripts", "checks", "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) < len(checkCases) {
		t.Fatalf("scripts/checks holds %d checks, want the %d rules split out", len(scripts), len(checkCases))
	}
	for _, src := range append(scripts, filepath.Join(root, "scripts", "lint-comments.sh")) {
		body, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(root, src)
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, rel, string(body))
	}
	return dir
}

func TestRunnerFailsAndPrintsEveryFailingHint(t *testing.T) {
	dir := runnerRepo(t, map[string]string{
		"web/e2e/a.spec.ts": "await page.waitForTimeout(500);\n",
		"e2e/a_test.go":     "package e2e\n\nfunc f() { time.Sleep(time.Second) }\n",
	})
	res := exec1(t, dir, midday, "sh", "scripts/lint-comments.sh")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1", res.code)
	}
	for _, want := range []string{
		"playwright-fixed-wait: wait for what the page shows, not a fixed time",
		"e2e-whole-second-sleep: poll for the change instead of sleeping whole seconds",
	} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
		}
	}
}

func TestRunnerPassesOnACleanRepo(t *testing.T) {
	dir := runnerRepo(t, map[string]string{"web/e2e/a.spec.ts": "await page.goto('/');\n", "web/package-lock.json": lockWith()})
	res := exec1(t, dir, midday, "sh", "scripts/lint-comments.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestInstallScriptsFailsWhenTheLockIsNotTracked(t *testing.T) {
	res := run(t, fixtureRepo(t, map[string]string{"web/a.txt": "x\n"}), "scripts/checks/install-scripts.sh")
	if res.code != 1 || !strings.HasPrefix(res.stderr, "install-scripts: web/package-lock.json is not tracked") {
		t.Fatalf("exit %d, want 1 naming the untracked lock\nstderr: %s", res.code, res.stderr)
	}
}

func TestRunnerPicksUpANewCheckFile(t *testing.T) {
	dir := runnerRepo(t, map[string]string{"web/e2e/a.spec.ts": "await page.goto('/');\n"})
	write(t, dir, "scripts/checks/always-fails.sh", "echo 'always-fails: a dropped-in check ran' >&2\nexit 1\n")
	res := exec1(t, dir, midday, "sh", "scripts/lint-comments.sh")
	if res.code != 1 || !strings.Contains(res.stderr, "always-fails: a dropped-in check ran") {
		t.Fatalf("exit %d, want 1 with the new check's message\nstderr: %s", res.code, res.stderr)
	}
}

// historyRepo builds the commits the history script reads and returns the repo.
func historyRepo(t *testing.T) string {
	t.Helper()
	dir := fixtureRepo(t, nil)
	commitAt(t, dir, "2026-03-01T12:00:00+0000", map[string]string{
		"scripts/checks/a.sh": "a\n", "scripts/checks/b.sh": "b\n", "scripts/checks/checks_test.go": "package checks_test\n",
	})
	commitAt(t, dir, "2026-03-02T12:00:00+0000", map[string]string{"web/x.txt": "x\n"})
	commitAt(t, dir, "2026-03-03T12:00:00+0000", map[string]string{
		"scripts/checks/a.sh": "a2\n", "scripts/checks/sub/d.sh": "d\n",
	})
	// 2026-03-05 in UTC, so the date shows the author's own offset.
	commitAt(t, dir, "2026-03-04T23:30:00-0800", map[string]string{"scripts/checks/c.sh": "c\n"})
	commitAt(t, dir, "2026-03-05T12:00:00+0000", nil, "scripts/checks/b.sh")
	git(t, dir, midday, "checkout", "-q", "-b", "side")
	commitAt(t, dir, "2026-03-06T12:00:00+0000", map[string]string{"scripts/checks/e.sh": "e\n"})
	git(t, dir, midday, "checkout", "-q", "main")
	git(t, dir, "2026-03-07T12:00:00+0000", "merge", "-q", "--no-ff", "-m", "merge side", "side")
	return dir
}

func TestHistoryPrintsOneLinePerCheckCommitOldestFirst(t *testing.T) {
	res := run(t, historyRepo(t), "scripts/checks-history.sh")
	want := strings.Join([]string{
		"2026-03-01 2", // a commit adding two checks
		"2026-03-03 2", // an edit and a nested script change nothing
		"2026-03-04 3", // a third check, dated in the author's offset
		"2026-03-05 2", // a deletion
		"2026-03-07 3", // a merge shows on the first-parent line only
		"",
	}, "\n")
	if res.code != 0 || res.stdout != want {
		t.Fatalf("exit %d\ngot:\n%swant:\n%s\nstderr: %s", res.code, res.stdout, want, res.stderr)
	}
}

func TestHistoryPrintsNothingWithoutCheckCommits(t *testing.T) {
	dir := fixtureRepo(t, nil)
	commitAt(t, dir, midday, map[string]string{"web/x.txt": "x\n"})
	res := run(t, dir, "scripts/checks-history.sh")
	if res.code != 0 || res.stdout != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

// hostEnvBad is every way a file can hand a child the raw host environment; line 3 of each is the hit.
var hostEnvBad = map[string]string{
	"e2e/append_test.go":          "package e2e\n\nfunc f() { cmd.Env = append(os.Environ(), \"A=1\") }\n",
	"e2e/range_test.go":           "package e2e\n\nfunc f() { for _, kv := range os.Environ() {} }\n",
	"e2e/sub/nested_test.go":      "package sub\n\nfunc f() { cmd.Env = os.Environ() }\n",
	"web/e2e/spread.ts":           "const a = 1;\nconst b = 2;\nspawnSync(BIN, [], { env: { ...process.env, A: '1' } });\n",
	"web/e2e/sub/entries.spec.ts": "const a = 1;\nconst b = 2;\nconst env = Object.fromEntries(Object.entries(process.env));\n",
}

func checkHostEnvHits(t *testing.T, res result, hits ...string) {
	t.Helper()
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\nstderr: %s", res.code, res.stderr)
	}
	for _, hit := range hits {
		if !strings.Contains(res.stderr, hit) {
			t.Errorf("stderr lacks the hit %q:\n%s", hit, res.stderr)
		}
	}
}

func TestE2EHostEnvNamesEveryShape(t *testing.T) {
	var hits []string
	for path := range hostEnvBad {
		hits = append(hits, path+":3:")
	}
	checkHostEnvHits(t, run(t, fixtureRepo(t, hostEnvBad), "scripts/checks/e2e-host-env.sh"), hits...)
}

// hostEnvCleaners is each shared cleaner reading the host environment, in its own file.
var hostEnvCleaners = map[string]string{
	"e2e/ships_helpers_test.go": "package e2e\n\nfunc (w *world) baseEnv() []string {\n\tfor _, kv := range os.Environ() {\n\t}\n\treturn nil\n}\n",
	"e2e/harness_test.go":       "package e2e\n\nfunc hermeticEnv(t *testing.T) []string {\n\treturn hermeticEnvFrom(t, os.Environ())\n}\n",
	"web/e2e/shipEnv.ts":        "export function cleanEnv(): NodeJS.ProcessEnv {\n  return Object.fromEntries(Object.entries(process.env).filter(keep));\n}\n",
	"e2e/deadline_test.go":      "package e2e\n\nfunc scrubHostAdmiralVars() {\n\tfor _, kv := range os.Environ() {\n\t}\n}\n",
}

func TestE2EHostEnvSkipsOnlyComments(t *testing.T) {
	files := map[string]string{
		"e2e/deref_test.go": "package e2e\n\n*env = os.Environ()\n",
		"e2e/doc_test.go":   "package e2e\n\n/*\n * not os.Environ()\n */\n// nor os.Environ()\n",
	}
	res := run(t, fixtureRepo(t, files), "scripts/checks/e2e-host-env.sh")
	checkHostEnvHits(t, res, "e2e/deref_test.go:3:")
	if strings.Contains(res.stderr, "e2e/doc_test.go") {
		t.Errorf("stderr names a comment:\n%s", res.stderr)
	}
}

// A file name must not pass itself off as a line inside a cleaner.
func TestE2EHostEnvReadsAColonInAPath(t *testing.T) {
	files := map[string]string{
		"e2e/ships_helpers_test.go":              hostEnvCleaners["e2e/ships_helpers_test.go"],
		"e2e/ships_helpers_test.go:4:/a_test.go": "package e2e\n\nfunc f() { cmd.Env = os.Environ() }\n",
	}
	checkHostEnvHits(t, run(t, fixtureRepo(t, files), "scripts/checks/e2e-host-env.sh"),
		"e2e/ships_helpers_test.go:4:/a_test.go:3:")
}

func TestE2EHostEnvAllowsTheCleaners(t *testing.T) {
	res := run(t, fixtureRepo(t, hostEnvCleaners), "scripts/checks/e2e-host-env.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestE2EHostEnvFlagsAUseBesideACleaner(t *testing.T) {
	files := map[string]string{
		"e2e/ships_helpers_test.go": hostEnvCleaners["e2e/ships_helpers_test.go"] + "\nfunc other() {\n\tcmd.Env = os.Environ()\n}\n",
		"web/e2e/shipEnv.ts":        hostEnvCleaners["web/e2e/shipEnv.ts"] + "\nexport function other() {\n  return { ...process.env };\n}\n",
	}
	checkHostEnvHits(t, run(t, fixtureRepo(t, files), "scripts/checks/e2e-host-env.sh"),
		"e2e/ships_helpers_test.go:10:", "web/e2e/shipEnv.ts:6:")
}

const gitEnvTS = "      env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_NOSYSTEM: '1', GIT_AUTHOR_NAME: 'Test', GIT_AUTHOR_EMAIL: 'test@example.com', GIT_COMMITTER_NAME: 'Test', GIT_COMMITTER_EMAIL: 'test@example.com' },\n"

// The git and fake-tailscale environments in the tree, which never run admiral.
func TestE2EHostEnvAllowsItsListedExceptions(t *testing.T) {
	res := run(t, fixtureRepo(t, map[string]string{
		"e2e/launchdata_helpers_test.go":  "package e2e\n\nfunc (w *world) git() {\n\tfor _, kv := range os.Environ() {\n\t}\n}\n",
		"e2e/faketailscale_whois_test.go": "package e2e\n\nfunc f() {\n\tcmd.Env = append(os.Environ(), \"FAKETS_DIR=\"+dir)\n}\n",
		"web/e2e/shell.ts":                gitEnvTS,
		"web/e2e/peek.spec.ts":            gitEnvTS,
	}), "scripts/checks/e2e-host-env.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func TestE2EHostEnvExceptionsAreNotForOtherFiles(t *testing.T) {
	files := map[string]string{
		"e2e/other_test.go": "package e2e\n\nfunc f() {\n\tcmd.Env = append(os.Environ(), \"FAKETS_DIR=\"+dir)\n}\n",
		"web/e2e/other.ts":  gitEnvTS,
	}
	checkHostEnvHits(t, run(t, fixtureRepo(t, files), "scripts/checks/e2e-host-env.sh"),
		"e2e/other_test.go:4:", "web/e2e/other.ts:1:")
}

func TestE2EHostEnvPassesOnTheTree(t *testing.T) {
	res := run(t, repoRoot(t), "scripts/checks/e2e-host-env.sh")
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("exit %d, want 0 and no output\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}
