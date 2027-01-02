# Testing

What to test, where each test goes, and how the tests are set up.

## What to test

Each behavior gets one test, at the lowest layer that can see it:

| The behavior | Its layer |
| --- | --- |
| Validation, parsing, config shape and migration, state logic, masking secrets | Go unit test in the package |
| What a route returns for a request | Go `httptest` against the handler |
| The new shell's UI state logic (stores, ordering, protocol replay) | Vitest (`*.test.ts`, Node) |
| What one component shows for a state, and what a click or key changes on screen when the server's answer is stubbed | Component test (`*.test.tsx`, Vitest with happy-dom) |
| A journey that crosses browser, server and tmux or a harness, and that no lower layer can see | E2E: Go `e2e/` for server and tmux, Playwright for the page |

A test earns its place when it would catch a bug a person could hit:

- Assert outcomes: the response, the page, the ship's status, the file on disk. A test that still passes after the code under it breaks, or fails after a refactor that keeps the behavior, is a change detector; rewrite it or delete it.
- Take expected values from the spec, the story or a worked example, never by recomputing them the way the code does.
- Pick one case per distinct rule. Spelling variants of one flag, every bidi code point, every way to write the same argument: one representative each.
- Test the inputs real callers send. The boundary validates; test it there, and trust the code behind it.
- Mock only what Admiral doesn't control: `gh`, the network, the clock. Use the real binary, tmux and the fake harness for the rest.
- Write an executable fake with `testexe.Write` (`internal/testexe`), never `os.WriteFile`, which can make its exec fail with "text file busy" on Linux.
- Get a compiled helper program with `testexe.Build`, never `go build` into a temp directory. It builds once into `admiral-tests` in the user's cache folder (`~/Library/Caches` on a Mac), shared by every worktree, and keeps the program: macOS's `syspolicyd` can crash when a program disappears while it checks it, and enough crashes freeze the Mac.
- Wait on a condition (a file, an API state, a locator), never on a fixed sleep. To show that something does not happen, poll it for its whole window after the test has seen what it starts from: `holdThat` for `hold`, `holdWindow` for a window of the test's own, or `holdClean` when the check returns the reason it failed (`e2e/harness_test.go`). Where the work that could do it has a completion signal, wait for that signal and look once. A negative check that passes after one look with no such signal proves nothing.
- A red test describes the behavior it expects. Once the code exists, the test file carries no header spelling out the interface it assumed.
- Text, class names, colors, layout and focus order are the designs' job. A Playwright test finds elements by role and accessible name, and asserts what the person sees happen.

### Component tests

A component test renders one component of the new shell in Node, under happy-dom with `@testing-library/preact`, and runs in `make check` with no browser. Write one for:

- What a component shows for a given state, including its empty and error states.
- A form's validation, and what enables or disables a control.
- What a click or key changes on screen, with `fetch` stubbed (`vi.stubGlobal('fetch', …)`) so the test also sees the request body.

Find elements by role and accessible name, as a person would, and assert what shows. Start from `src/app/Composer.test.tsx` and `src/app/QuestionCall.test.tsx`.

- Stub `fetch` or mock `./api` in every test. happy-dom's `fetch` is real, and no test touches a network.
- Module-level state (the skills cache, global signals) persists within a file. Reset it with `vi.resetModules` or give each test its own inputs, so no test depends on order.
- Never import `src/app/main.tsx` (CSS, router, WebSockets, the service worker). A component that reads a global store or opens a WebSocket (`Shell`, `ShipView`) is covered by E2E or by its view model in Vitest.
- With fake timers, a real `Response` body settles on `await vi.advanceTimersByTimeAsync(0)` (see `UpdateBadge.test.tsx`).
- A Preact controlled `<select>` goes back to its stored value only on a re-render. When a change leaves the signal and state as they were, the select keeps the user's pick, so a test answers the already-stored value to see it.
- happy-dom has no layout and no real touch. Whether a thing fits, scrolls sideways, sits under a sheet or takes a tap stays in Playwright.

### Playwright and E2E

An E2E test is a journey a person takes that crosses the browser, the server and tmux or a harness, and that no lower layer can see. Pull requests run every Playwright journey on Ubuntu; the ones tagged `@critical`, a short list of flows Admiral cannot ship broken, also run on macOS and in the release. Find them with `grep -n '@critical' web/e2e/*.spec.ts` or `npm --prefix web run e2e -- --list --grep @critical`. A new E2E test needs a reason no lower layer works, stated in the PR: extend the journey that already visits the screen first, and move a check that only needs a component's state down to a component test.

An E2E test is reliable when:

- It waits on a condition (a locator, an API state, a file), never a fixed sleep, and a negative check holds for its whole window (see above).
- It owns everything it touches: its own Admiral, `$ADMIRAL_HOME`, tmux socket and port, with no state shared with another test and no order it depends on.
- It ends what it starts, in order: Admiral first, then `tmux -S <home>/tmux.sock kill-server`, and the same on each `<home>/tmux/*.sock` it started (`stop` in `web/e2e/fixtures.ts` does both). A leash over the home (`internal/sessionhost/tmuxtest/leash.sh`) does the same when the test process dies before its cleanup runs.
- Its data is deterministic: fixed names and seeds, no random value a check depends on, and no real clock where a fake one will do.
- It uses no real network and no real home (see `testing/fakes.md` for the network part), and waits after seeding state as AGENTS.md's "Running the tests on a Mac" says.
- It reads nothing about the Mac it runs on: no installed app, no tool on `PATH` beyond tmux, git and node, nothing under `~/.config`. The release runs on a clean runner, so a test that leans on your Mac passes for you and fails every release. A test-build seam (`cmd/admiral/*_e2e.go`) answers from its variable alone and, unset, gives the clean runner's answer, never the machine's.

A flaky test is a bug. Find the race and fix it, and explain the race in the PR. Never add a retry, a longer timeout or a skip to make a test pass.

On CI, Playwright runs a failed test again, up to twice (`retries` in `web/playwright.config.ts`), because a browser on a shared runner can stall for reasons no test controls. A test that then passes leaves the run green and is reported flaky: `web/e2e/flaky-report.ts` lists it, and `scripts/flaky-issues.sh` opens a GitHub issue labeled `flaky` for it, or comments on the open one. The issue names the first failed attempt's step with its file and line: the one that failed, or had not finished when the test timeout ended it. A timeout with nothing left running names the last step that ran. A run with a flake uploads the failed attempt's trace as a `playwright-traces*` artifact, and the issue links it. A test that fails every attempt still fails the run. Those issues are bugs to fix at the cause, like any other. Locally and in the Go suites a failure is a failure: nothing retries.

A Playwright test has one clock, its own deadline (30 s). `web/playwright.config.ts` sets `expect.timeout` to 0, so an assertion or poll waits on its condition until the test ends, and a spec sets no timeout of its own (`make check` fails a `timeout` option, `setTimeout` or `slow` on a test, `setDefaultTimeout`, `setDefaultNavigationTimeout`, and `actionTimeout` or `navigationTimeout`). A wait that runs long means the page or server shows progress late: fix that, or make the production delay injectable (list below). A test's own seeding runs inside that deadline: build a git history with one `git fast-import` (`auditRemote` in `web/e2e/orders.ts`), not a git process per commit, which costs seconds on a runner. Journeys chained into one test share that deadline: give each its own test and only the seeding it reads (`web/e2e/orders.spec.ts`).

On CI a Playwright run fails when a test takes more than half its timeout (`web/e2e/half-timeout.ts`); fix or split it, never raise the timeout.

The same reporter prints the steps that took the time for every test over a third of its timeout, near misses included, and writes them to `web/test-results/slow-tests.txt`. A passing CI run uploads that file as a `slow-tests-*` artifact; a run that failed or had a flake also has it among its traces.

Playwright drives the new shell at `/app/` only; the old UI is frozen and has no browser tests.

## Writing tests that don't flake

Most flakes are one of a few shapes. Lint catches the ones it can see; the rest are on whoever writes the test.

- **Wait on a signal from the writer, not on time.** A test waits for the thing that proves the work happened: a channel the code closes, a gate it passes, a file it writes, what the page shows. `time.Sleep` in a Go unit test fails `make check` (`scripts/checks/unit-test-sleep.sh`); `unit-test-sleep.baseline` lists the old sleeps per file, a file may only drop below its count, and you lower the count when you remove one.
- **Inject the clock.** Code that waits a period takes its clock or its period from the caller, so a test moves time instead of sleeping through it (the seams below).
- **Ask the source of truth, not a cache.** Assert on what the server or the page now says, not a copy read before the change landed. In Playwright that means a web-first assertion (`await expect(locator).toHaveText(...)`), which waits, rather than `expect(await locator.textContent())`, which reads once.
- **End what you start before the test ends.** A goroutine a test starts must return before its cleanups run: start a `Service.Run` or a host's `Run` with `tmuxtest.Go`, which cancels and waits, never a bare `go`. A fake that blocks also returns when its context ends, or the wait deadlocks. CI runs the unit tests with `-race`, which fails a goroutine that touches a test's state after it ended.
- **Seal the test from the host.** No real network, home, installed app or tool beyond tmux, git and node (above).
- **Respawn a pane with `tmuxtest.Respawn`.** A `respawn-pane -k` or `respawn-window -k` that kills a running program can hang the tmux server; `scripts/checks/respawn-kill.sh` fails one outside the helpers that end the program first.
- **Hold a FIFO open before its writer starts.** Open it with `os.OpenFile(x, os.O_RDWR, 0)` and read from that handle: macOS can leave a reader asleep in open after the writer has come and gone. `scripts/checks/fifo-read.sh` fails an `os.ReadFile` or `os.Open` of a FIFO the test makes.

`eslint` lints `web/e2e` with `eslint-plugin-playwright` (`web/eslint.config.js`): it fails an unawaited action or assertion, a one-shot read where a web-first assertion waits, element handles, fixed waits, `networkidle` and `force`. A deliberate exception goes in `web/eslint-suppressions.json` with `npx eslint --suppress-rule <rule>`, and the PR says why; `force` is right only for tapping a control that is `aria-disabled` on purpose.

## The Windows runner

The `windows` job in `ci.yml` builds every package's test binary except `e2e/`'s, then `scripts/windows-tests.ps1` runs them on `windows-2025` as a new standard user, so they run as on an engineer's PC, not elevated. It passes `-test.short` and no `-race`, and also builds `cmd/admiral` with `-tags e2e`. Every package runs even when one fails, and the job ends with the pass, fail and skip counts, each skip reason and the failed packages' logs. Each binary has 3 minutes, after which it panics with every goroutine's stack.

The job ends by building the Windows release and smoke-checking it with `packaging/windowsrelease/build.sh`, the script a `windows-release.yml` dry run runs, and by validating the rendered WinGet manifests when the image has `winget`.

A test skips on Windows only through a reason that says what is missing. `internal/testexe` has the helpers:

- `NeedPOSIXShell(t)` for a test that runs an `sh` script or a fake written in `sh`. `Write` calls it itself.
- `NeedFileModes(t)` for a test that takes permission away with mode bits, and `ModeBits()` to leave out just an assertion on them.
- `SetHome(t, dir)` in place of `t.Setenv("HOME", dir)`: Windows reads `USERPROFILE`, and a test that sets only `HOME` reads the real profile there.
- `childenvtest.Fresh(t)` and `Check` (`internal/childenv/childenvtest`) to prove a child starts from `childenv.Base()`, and `Scrubs` to prove a scrub ignores case on Windows alone.
- `childenvtest.SplitPath(t)` gives the base environment and the process each a `PATH` of one empty folder and an empty `ProgramFiles`, to see which a lookup reads, and `childenvtest.Program(t, dir, name)` puts an empty executable there.
- `ADMIRAL_TEST_WRITES_USER_PATH=1` opts in to the test that writes the user's `Path` in the registry. `scripts/windows-tests-as-user.ps1` sets it for the runner's throwaway account; leave it unset on a real one.
- `ADMIRAL_TEST_REGISTERS_TASK=1` opts in to the test that registers, runs and deletes a real scheduled task under a test name. The same script sets it.
- `Program()` for a program that exists everywhere, and `Abs(path)` for a made-up absolute path, which Windows takes only with a drive.

Git on the runner converts line endings, so `.gitattributes` turns that off for the checkout. A ConPTY opened in a runner has no console window, so what the job proves about terminals does not stand in for a person's Windows Terminal.

## How the tests are set up

Admiral keeps its data in `$ADMIRAL_HOME` (default `~/.admiral/`). Every test starts the binary with a fresh temporary one on a free port, so tests never touch yours. The e2e env builders (`world.baseEnv`, `hermeticEnv`, `cleanEnv`) pass a child no `ADMIRAL_*` variable of the host, only the ones they set themselves.

Every Go e2e test owns its home, tmux socket and port, so the tests run in parallel: each top-level test calls `t.Parallel()`, and `make e2e` runs `E2E_PARALLEL` at a time: 3/4 of the cores, at least 1, or 12 when the core count can't be read (12 on a 16-core Mac, the fastest setting that passed run after run there). Set `E2E_PARALLEL=n` to override it. `make release` rebuilds `web/dist` in the checkout, so a packaging test that builds or reads a release is a subtest of `TestPackagingReleaseBuilds` (`e2e/admiral_release_group_test.go`), which runs them in turn beside the other tests; the other packaging tests stay serial, except the `brew` formula audit.

`make test-go` runs `internal/ships` alone with `-parallel $(SHIPS_PARALLEL)`, one test per core and at least 6, because its tests mostly wait on tmux. A new test there calls `t.Parallel()` unless it changes something process-wide, such as `t.Setenv` or a package variable: Go runs the serial tests one at a time, so their time adds straight to the package's.

GitHub's `macos-latest` runner has 3 CPU cores and 7 GB ([runner specs](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)), and races that this Mac's 16 cores hide show up there. A race fails only some runs. A red run is a bug to fix, never a rerun. Loading this Mac with CPU hogs, even with `GOMAXPROCS=3`, passed 10 runs out of 10 while the runner failed about half of main's pushes, so it is no stand-in for the runner.

The Ubuntu runner image is pinned (`macos-latest` is the one image that is not), and bumping a pinned image is its own PR, proven green on the runners.

The `playwright` shards run as root in the official Playwright image (`container:` in `ci.yml`), which holds WebKit and its system packages. Its tag matches `@playwright/test` in `web/package.json`: bump both in one PR, or `make check` fails (`scripts/checks/playwright-image-version.sh`). A tool the image lacks goes in the job's `apt-get install` step.

The Go e2e suite has one clock, `go test -timeout` (`E2E_TIMEOUT`, 20m). A request or wait has no budget of its own: it blocks on `testCtx(t)`, which ends shortly before that deadline, so a slow machine is slow but not red. Wait with `eventually` or `until` in `e2e/deadline_test.go`. A test that hangs fails near the deadline after logging every live Admiral's stderr and goroutine stacks (they get SIGQUIT), and a watchdog does the same just before the binary's timeout panic. Keep a fixed time only where Admiral's own timeout is the behavior under test, set short through its variable below.

A Go e2e wait that is meant to stay red runs until `testCtx` ends: the binary's deadline minus `testMargin`, 45 s (`e2e/deadline_test.go`). Run such a test under a short `-timeout` just over 45 s.

The e2e harness shortens Admiral's production delays through environment variables that take a Go duration (`internal/delay`):

- `ADMIRAL_WAKE_DEBOUNCE` (10 min): how long the newest waking event must have waited before a moored ship wakes. The e2e sets it small and writes the review's `submittedAt` just after the ship moors (`fakeGH.prEvents`).
- `ADMIRAL_STALL_WAIT` (10 min): how long a ship waits at one stop with a stall sign before it is nudged. Set only by the test of the variable, which moves an injected clock as the other stall tests do.
- `ADMIRAL_SAIL_OFF_DELAY` (3 s): every Admiral in the suite runs with `sailOff` (1 s).
- `ADMIRAL_SHIP_SETTLE_GRACE` (15 s): how long a clean end waits for a moor before its ship card says sailed off. The Playwright `mooringEnv` defaults to `3s`, and scout journeys whose ships never moor pass `300ms`.
- `ADMIRAL_NO_HOOK_WAIT` (10 s): set only by the tests of the no-hook rule.
- `ADMIRAL_CALL_TIMEOUT` (10 s, a plugin's time to answer): set only by the tests of a hung plugin.
- `ADMIRAL_WALL_CLOCK_MINUTE` (1 min): the unit of a fleet's `wall_clock_minutes`, which is also what sets how soon the scheduler checks a worker ship's deadline. The wall-clock e2e sets `3s`.
- `ADMIRAL_CHAT_RESET_IDLE` (10 min): AdmiralBot's short idle window before a scheduled reset; the long window is 6 times it. Set only by the tests of scheduled resets.
- `ADMIRAL_CHAT_FLUSH_WAIT` (3 min): how long a reset or an idle New chat waits for the hidden flush turn. Set by every test whose reset or New chat meets a flush the fake never ends.
- `ADMIRAL_CHAT_WATCH_EVERY` (500 ms): how often each running chat's transcript is reread when no host event woke it, which is how long a line written to a chat transcript takes to reach the page. The Chat surface journey sets `50ms`.
- `ADMIRAL_CAMPAIGN_PAGE_FLOOR` (30 s): how often, at most, opening a campaign's page rereads its tree. Set by AdmiralBot's campaign journey, which closes the campaign and opens the page to see it end.
- `ADMIRAL_STATION_OFFLINE_AFTER` (30 s): how long a paired station is unreachable before it counts as offline. The stations journey sets `2s`.
- `ADMIRAL_CREW_PLAN_QUIET` (15 s): how long after a fleet's newest crew note its waiting scopes are planned. Set by the crew notes journeys and the Go e2e tests that wait for a plan.
- `ADMIRAL_UPDATE_FIRST_CHECK` (1 min): how long after start the update check makes its first request. Set by the update badge journey, with the two seam variables below.

A test sets its own value through `world.extra`.

A routine's schedule runs on the scheduler's clock, which the routine store also stamps routines with. In a `-tags e2e` build, `ADMIRAL_E2E_CLOCK` names a file holding that clock's time (RFC 3339), and only the test moves it: `w.routineClock()` starts it at the wall clock and returns the next minute boundary, and `w.setClock(at)` moves it, so a routine due at that minute runs once the test moves the clock there, with no real wait.

A lost station tmux server is reconnected after a second. In a `-tags e2e` build, `ADMIRAL_E2E_STATION_GATE` names a FIFO, and the station's reconnect waits until a test opens it to write: `TestFleetServerDeath_StationServerSparesTheFleets` uses it to write to fleet ships while the station is down.

Tests sit at two seams. `e2e/` (Go) starts `bin/admiral` and drives it over HTTP and WebSocket. Its packaging checks (the release tarball, the install script, the formula and the service) carry the `packaging` build tag: `make e2e` leaves them out, and `make e2e-critical` runs them on pull requests and in the release (see [releasing](releasing.md)). `install.ps1` has its own tests in `packaging/`, which run only on Windows, in the `windows` job. `web/e2e/` (Playwright, WebKit, touch) loads the new shell at `/app/` in two projects: `ipad-landscape` (1194x834) runs every spec but the `*-phone.spec.ts` ones, and `phone` (402x874) runs only those. Vitest covers the new shell's pure UI state logic and, in `*.test.tsx` under happy-dom, its components; the frozen old UI has a few Vitest files of its own in `web/src/`, such as `ships.test.ts`.

The packaging checks fake `systemctl`. What needs a real Linux machine (Linuxbrew, the systemd user manager) is `packaging/smoke-linux.sh`, run by the `linux-package` job in `linux.yml` (amd64, on pull requests) and by the `smoke-linux` job in `release.yml` (amd64 and arm64). Both jobs download from apt and Homebrew, the one exception to no real network: installing through them is what it tests.

- A fresh git worktree has no `web/node_modules`: run `npm --prefix web ci` before `make build`, or the build fails with `vite: command not found` and an e2e run then fails on `bin/admiral not found`.
- Run `make` and `evidence.sh` from the repo root: `evidence.sh` runs in the shell's current directory, and from `web/` `make e2e` finds the `e2e` directory and does nothing, while `make build` fails with "No rule to make target".
- `make e2e` runs the Go e2e (`go test ./e2e/...`) and then `npm --prefix web run e2e`. It is not a step before a push: pull request checks run both (see "The merge gate" in [`AGENTS.md`](../../AGENTS.md)).
- `go build -tags e2e -trimpath -o bin/admiral ./cmd/admiral` builds an e2e binary without the web build, because `web/dist/.gitkeep` is tracked (`//go:embed all:dist`, `web/embed.go`). It embeds a stale or empty UI, so it serves the Go e2e only, not `npm --prefix web run e2e`.
- Run the web tools through their npm scripts: `npm --prefix web run test -- <files>` and `npm --prefix web run lint`. From the repo root, `npm --prefix web exec -- vitest run <file>` skips `web/vitest.config.ts` (no happy-dom, projects or setupFiles) and finds no tests, and `exec eslint <path>` fails because ESLint finds no `eslint.config.*` there.
- Callers of `startAdmiral` in `e2e/` run `t.Parallel()`, and `t.Setenv` panics in a parallel test, so pass the variables through its variadic `env ...string`, which is appended last. The `t.Setenv` HOME that `hermeticEnv` passes through is for a caller that is not parallel.
- `web/playwright.config.ts` has `testDir: './e2e'` and no git filter, so an untracked spec under `web/e2e/` runs in `make e2e` in that worktree.
- Packages with many tests keep their setup in `new*Rig` helpers; read the package's test files for one before building your own. `internal/routines` has `newRig` (`routines_test.go`) for Store tests and `newHarness` (`scheduler_test.go`) for scheduler, events, digest and quota tests. `internal/ships` has `newWakeRig(t, maxShips)` (`wake_tmux_test.go`), its method `mustLaunch(t, mod)` (`launchkey_test.go`) and `outcomeLines(t, home, ship, event)` (`actor_test.go`).
- To mutation-test a `scripts/checks` test without editing the checkout, run it with `go test -count=1 -overlay` (Go's test cache doesn't see a change to the shell script), mapping `scripts/checks/checks_test.go` to a copy whose `repoRoot` returns a scratch directory holding the broken script at `scripts/checks/<name>.sh`. Overlay paths are absolute, and `-run` names the one case, because the scratch directory holds only that script.
- `checkCases` asserts one `want` hit per bad fixture, so a check that catches several shapes needs a test of every shape (`TestReplacedFileReadNamesEveryReader` is an example).

The push path is tested against `internal/push/pushtest` (a fake TLS push service, a subscriber that decrypts per RFC 8291 and a VAPID verifier). Unit tests hand the sender that service's client. The Go e2e starts `bin/admiral` with `ADMIRAL_PUSH_TEST_ROOTS=<path to a PEM file holding the fake's certificate>`, which only a `-tags e2e` build honors (`make build` does; `make release` does not, and a packaging test checks the release lacks the name), and which also lifts the refusal of loopback destinations for that run.

The update check never reaches GitHub in a test. Unit tests give `update.Options` a `BaseURL` (an `httptest` server) and a fake `Clock` whose `After` channels the test fires by hand. A `-tags e2e` build requests nothing unless `ADMIRAL_UPDATE_TEST_URL` (a local releases origin) and `ADMIRAL_UPDATE_TEST_VERSION` (the running version, since `make build` is `dev`) are both set, which the update badge journey in `web/e2e/shell.spec.ts` does with a Node server.

The latest Commodore version check follows the same pattern: unit tests give `commodore.LatestOptions` a `BaseURL` and a fake `Clock`, and a `-tags e2e` build requests nothing unless `ADMIRAL_COMMODORE_TEST_URL` is set (`ADMIRAL_COMMODORE_FIRST_CHECK` shortens its first wait).

Test browsers are silent: the `browser` fixture in `web/e2e/fixtures.ts` gives every context an init script that ends the page's Web Audio graph at a gain-0 node, and `make check` fails a spec that imports `test` from `@playwright/test` or launches its own browser.

The Playwright journey for Web Push (`web/e2e/shell.spec.ts`, `installed app`, helper `web/e2e/push.ts`) fakes the browser's side: WebKit under Playwright has no `PushManager` and a real subscription would point at Apple's or Google's service. An init script stubs `PushManager`, `ServiceWorkerRegistration.prototype.pushManager` and `Notification` (permission granted, state in `localStorage` so a reload keeps it), and its `subscribe` hands out an endpoint on an HTTPS fake push service in Node (an openssl certificate in `admiral.home`, passed to Admiral as `ADMIRAL_PUSH_TEST_ROOTS`). The test holds the subscription's key pair and decrypts what the Mac posts. The worker's `push` and `notificationclick` handlers are not run in a browser; vitest covers their pure parts and `swBuild.test.ts` checks the built `sw.js` carries them.

`internal/crew/testdata/crew-resolution/` and `mission-files/` are byte-exact copies of the shared fixtures in `jbuffin/skills` (symlinks kept; `SOURCE` names the commit). Re-sync them with `internal/crew/testdata/sync.sh <skills checkout>`, or one by adding its folder name.

Tests that launch ships, need orders, `gh`, `tailscale` or a LAN use the fakes described in [`testing/fakes.md`](testing/fakes.md).

### Driving a running Admiral outside the suite

For a check by hand or a throwaway Playwright driver:

- Keep `$ADMIRAL_HOME` to 74 bytes or less, so every fleet's tmux socket path fits ([ADR 0070](../adr/0070-each-fleet-runs-on-its-own-tmux-server.md), `internal/sessionhost/socket.go`).
- In a fresh browser context with an iPhone or iPad user agent, or a Mac one reporting more than one touch point, the "Add Admiral to your Home Screen" sheet covers the shell once the ships link is open (after pairing, on a device that must pair): tap "Got it" before anything else in the shell (`web/src/app/ShellOverlays.tsx`, `InstallPrompts.tsx`, `installSheet.ts`, `ios.ts`).
- The Playwright fixtures start the checkout's `bin/admiral`, whatever `BIN=` a build used, unless `admiral.start` is given a `binary`.
- The Playwright config uses WebKit only, so a Chromium check needs `npm --prefix web exec playwright install chromium` first, or `executablePath` pointing at an installed Chromium browser.
- A driver outside the repo can import a checkout's `web/e2e/fixtures` through a symlink, with a `package.json` holding `"type": "module"` beside it.
- Run that driver with the checkout's `web/node_modules/.bin/playwright test -c <config beside the script>`: plain `node` fails on the fixtures' extensionless imports.
