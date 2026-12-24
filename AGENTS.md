# Admiral

Visual dashboard that launches coding-agent sessions in the background and lets the engineer watch and attach to them. The build has started; designs live in `designs/`.

## Agent skills

### Issue tracker

Issues live in GitHub Issues for jbuffin/admiral. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary (needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

## Building Admiral

Before writing code, read in this order:

1. `GLOSSARY.md`: the words Admiral uses.
2. `designs/redesign/` and the [wireframe canvas](https://claude.ai/artifact/MS8gLZsMr1NJUiCjw6arqu): the reference for the new shell's look, layout and motion. `designs/prototype/index.html` and `designs/README.md` describe the old UI, which is frozen until the new shell replaces it.
3. [Admiral MVP spec](https://github.com/jbuffin/admiral/issues/45): what to build, as user stories and implementation decisions. Behavior wins over the designs; the designs win on visual detail.
4. `docs/adr/`. Open questions are GitHub issues. Do not build a part that depends on one until it is resolved and recorded.

Wherever the UI shows markdown, render it with the shared renderer in `web/src/app/markdown.ts` (`renderMarkdown`, or its restricted variants for short text). Never show it as raw text and never add a second renderer.

Touch must work on iPad Safari. Use the harnesses' official logos on flags; never redraw them.

### Tests

A test checks a behavior a person or caller can see: an API response, what the page shows, a ship's status, a file written. Refactoring the code under it leaves it green. Test each behavior once, at the lowest layer that sees it, and read the layer table in [`docs/agents/testing.md`](docs/agents/testing.md) before adding a test. An E2E test is a journey a real person takes through the new shell at `/app/` that crosses browser, server and tmux or a harness and that no lower layer can see; extend an existing journey before adding one. A component's states, validation and what a click changes with the server stubbed are component tests (`*.test.tsx`). A flaky test is a bug: fix the race, never add retries, longer timeouts or a skip. Playwright alone retries on CI, and a test that passes on a retry gets a GitHub issue labeled `flaky`; read "Writing tests that don't flake" in the testing doc before writing a test.

### Comments

Match the comment density of the code around it; most functions need none. A comment says why, in one line: a hidden constraint, an invariant, a workaround with its link, or behavior that would surprise a reader. Names and code say what. Issue numbers, history and review notes go in the commit or PR, where they don't rot.
`make check` fails on an issue number (`#` and digits) in a Go or TypeScript comment. A review finding that repeats gets a check in `scripts/checks/` (one rule, one-line fix hint), not another doc paragraph; `make checks-history` shows how many there are over time.

### More docs

Read these when the task touches the area:

- [`docs/agents/codebase.md`](docs/agents/codebase.md): the index of area files: one line per area saying what it covers and when to read it; open it to find the file for the part you're changing.
- [`docs/agents/testing.md`](docs/agents/testing.md): what to test and at which layer, the test seams and `$ADMIRAL_HOME` isolation. Read it before writing or changing a test.
- [`docs/agents/testing/fakes.md`](docs/agents/testing/fakes.md): the fake harnesses and their cue language, the test sources, fake `tailscale` and the faked LAN (the fake `gh` is in `docs/agents/testing/fake-gh.md`). Read it before writing a test that launches a ship or needs one of them.
- [`docs/bridge-protocol.md`](docs/bridge-protocol.md): the bridge WebSocket messages. Read it before changing the bridge or `web/src/bridgeLink.ts`.
- [`docs/session-host-protocol.md`](docs/session-host-protocol.md): the frames and messages between the session host and its clients. Read it before changing `internal/conptyhost/` or the pipe client.
- [`docs/api.md`](docs/api.md): the HTTP and WebSocket shapes a client reads, starting with a ship's conversation. Read it before changing `internal/shipconv/` or a client of it.
- [`docs/cli.md`](docs/cli.md): every `admiral` command and the setup answers file. Read it before changing `internal/cli/`.
- [`docs/crew-sharing.md`](docs/crew-sharing.md): publishing crew members to a share repo, public or private, and importing them, with the sidecar, the privacy checks and the update check. Read it before changing crew sharing or the files a fleet's crew directory may hold.
- [`docs/agents/releasing.md`](docs/agents/releasing.md): the Release workflow, its one-time setup and the manual fallback. Read it before cutting a release or changing `release.yml`.
- [`docs/personal-builds.md`](docs/personal-builds.md): building with the official harness logos. Read it before touching `web/logos/` or `web/src/Logos.tsx`.

### The merge gate

A pull request's checks are the gate: every one is green on its head commit before it merges.

| Check | What it runs |
| --- | --- |
| `ubuntu` | `make check`: build, lint, the unit tests that need neither tmux nor macOS, and `make check-windows` (build and vet for `windows/amd64` and `windows/arm64`, with the `e2e` and `packaging` tags too) |
| `linux-e2e` | `make test` and `make e2e-go` on `ubuntu-24.04` with tmux: every unit test, the Go e2e and the packaging checks |
| `linux-package` | `packaging/smoke-linux.sh` on `ubuntu-24.04`: the built tarball installed with `install.sh` and Homebrew, and the real systemd service through stop, start, restart, a crash and uninstall |
| `playwright-1`, `playwright-2`, `playwright-3` | every Playwright journey, in three shards |
| `macos-test` | `make build`, `make vet` and `make test-go`: build, `go vet` and every Go unit test; Vitest and the rest of `make lint` run on Ubuntu only |
| `macos-e2e` | `make e2e-critical`: the Go e2e, the packaging checks and the `@critical` journeys |
| `windows` | `go test -short` of every package but `e2e/`, without `-race`, on `windows-2025` as a standard user ([the Windows runner](docs/agents/testing.md#the-windows-runner)) |

Report a PR as ready only when its `mergeStateStatus` is `CLEAN` and its head commit's `statusCheckRollup.state` is `SUCCESS`, and explain anything else first. Admiral needs both ([ADR 0071](docs/adr/0071-no-merge-over-a-failing-or-running-check.md)): `CLEAN` alone ignores a canceled duplicate run, which still leaves the PR red.

A PR merges only when its branch holds the newest `main` ([ADR 0083](docs/adr/0083-a-pull-request-merges-only-up-to-date-with-main.md)). `gh api 'repos/{owner}/{repo}/compare/main...<branch>' --jq .behind_by` prints 0 when it does. `mergeStateStatus` `BEHIND` means it doesn't, but a PR also missing its macOS checks may show `BLOCKED`. Otherwise merge `main` into the branch and push. In a stack, every layer's branch must print 0; if one doesn't, rebase the whole stack with `gh stack sync`. Admiral's Update branch is for single PRs.

A red check is a bug. Fix it at its cause, in this PR or in one that merges first. A rerun is never the fix, and "pre-existing" or "unrelated" doesn't make it mergeable.

The runners do the heavy testing. Locally, run only the single test you are changing (`go test -run '^TestName$' ./internal/<pkg>/`; for e2e, `make build` first), plus `make lint`. Don't run full suites, repeats or CPU load on a Mac to stand in for a runner.

A unit test that needs tmux or macOS skips under `go test -short`, the way `needTmux` in `internal/sessionhost/host_test.go` does, so `make check` stays green on Ubuntu.

Keep the `@critical` set to the flows Admiral cannot ship broken: they are what runs on macOS, whose runner's virtual GPU resets under WebKit, so the full browser matrix flakes there (#94).

#### The macOS checks

A push starts every check except `macos-test` and `macos-e2e`. Those two start when a label is added to the pull request, and they must pass on its head commit before it merges. Whoever finishes the PR starts them: a ship does it before it reports done, since Admiral doesn't wake a ship for them and its prompts name only `gh pr checks --watch`.

Start them once the work is finished and reviewed, the branch holds the newest `main`, every other check is green on the head commit and the PR has no merge conflict. An update from `main` discards a macOS run, so update first, wait for the other checks, then start:

```sh
gh pr edit <number> --remove-label run-macos
gh pr edit <number> --add-label run-macos
```

Run both, in that order, as two commands: adding a label the PR already has starts nothing, and one `gh pr edit` with both flags sends the two changes at once.

Then wait until `macos-test` and `macos-e2e` both show on the head commit and pass, and apply the ready rule above. `gh pr checks --watch` alone isn't enough, because it doesn't list a check that never started. Until the two run, GitHub holds the PR as `BLOCKED` though every listed check is green (Admiral shows it held), so on a `BLOCKED` PR that is up to date with `main`, look for them on the head commit first.

- A new head commit has no macOS checks: after a push, an update from main or GitHub rebasing a stack, start them again.
- A macOS check that fails is a red check: fix its cause, push, and start the run again. Labeling a new head is its first run; labeling the same head again after a failure is a rerun.
- A pass counts for seven days. After that, start the run again.
- Any label added to the PR starts a run, which makes the two checks pending until it finishes.
- If the label starts no run, the PR has a merge conflict or its merge commit predates the label trigger: update the branch from main, push, and run both commands again.
- In a GitHub stack every layer needs its own run: start them when the whole stack is finished, and merge it whole. In a chain of PRs that isn't a GitHub stack, only the PR that targets main needs one.
- A PR whose base and own branch both lack the label trigger still runs macOS on each push and ignores the label.

### Running the tests on a Mac

- Run one Playwright suite at a time on a machine. Several runs at once (each with its own WebKit workers and trace screenshots) can exhaust WindowServer's IOSurfaces and crash it, which logs you out. Local runs use 3 workers and no trace screenshots (`web/playwright.config.ts`); CI keeps the defaults.
- Admiral's tmux server outlives Admiral by design, and so does any tmux server a test starts. A Go unit test puts its sockets under `tmuxtest.Dir(t, prefix)` (`internal/sessionhost/tmuxtest`): its cleanup kills every server under the directory, fails the test if one outlives that, and a leash kills them even when the test process is killed or times out. Start a Host or Set with `tmuxtest.Go` after `Dir`, so its `Run` has returned before the kill; a `Run` still going starts its server again. A test that starts Admiral must stop it before `tmux -S <home>/tmux.sock kill-server` and the same for each Fleet server under `<home>/tmux/*.sock`; `newWorld` in `e2e/` and `stop` in `web/e2e/fixtures.ts` do this, each with a leash over the home.
- After seeding state through the API or a file (an order, a ship, a config edit), wait for the change to show in the API or the page before reading it. Reading it once right away races the source's refresh.
- Give fake secrets in tests plain values such as `fake-token-work-2`, or the `decoy-secret-<hex>` form that `.gitleaks.toml` allowlists. A key-shaped value such as `ghp_…` fails the secret scan, and clearing it from the branch takes a history rewrite.
- A full-history `gitleaks detect` reports 8 known `generic-api-key` hits in commit `27d309a4`, in `internal/conversation/testdata/copilot-server-stream.events.jsonl` and `copilot-server-stream.jsonl`. Scope a branch's secrets check with `--log-opts=<base>..HEAD`.

### Order sources and settings

- The server masks secret settings, including values inside arrays, as `__admiral_unchanged__`, and restores them on save. A settings control keeps that marker intact: a list whose stored value holds the marker stays a JSON field. Decide from what the server actually masked (`maskSecrets` in `internal/sources/service.go`), not from schema keywords alone.
- A settings change or Restart reuses the source's runner (`internal/sources/supervisor.go`), so its panels' last orders and errors carry over to the new process. Adding a source, or removing and re-adding it, starts a new runner with none.
