# What the test fakes and seams need on a Windows runner

Research for [Research: what do the test fakes and seams need on a Windows runner?](https://github.com/jbuffin/admiral/issues/1193), on the map [Map: build the Windows port](https://github.com/jbuffin/admiral/issues/1191). Read against `main` at `3955cba3` (2026-12-03). The [Windows port spec](https://github.com/jbuffin/admiral/issues/1150) puts `go test -short` and the session host conformance suite on a `windows-2025` runner, and no e2e suite.

## Summary

- **The e2e fakes are all `/bin/sh` (or Python) scripts with no file extension.** Windows can't start them: `exec.LookPath` only finds names with a `PATHEXT` extension, and `CreateProcess` refuses a script. Every short-suite test that runs one fails on Windows until it gets a Windows form or is kept off Windows.
- **The short suite already runs them.** Thirteen unit-test files outside `e2e/` call the fake harness, fake `gh`, fake `tailscale` or fake `gitleaks`, and none skip under `-short`. Another 48 test files write their own `#!/bin/sh` stand-ins. They pass on Ubuntu because Ubuntu has `sh`.
- **No short test needs tmux.** The short suite passes on this Mac with tmux taken off `PATH`. Every tmux test skips through `testing.Short()`. No short test needs macOS either: CI runs the same set on Ubuntu, and the one `runtime.GOOS` check (`internal/cli/guard_scout_test.go:551`) is already a gate.
- **Before any test runs, the code has to build.** `GOOS=windows go build ./...` fails today in ten packages on Unix-only `syscall` calls (see below). That is slice 3 of the spec. Fifteen test files also use Unix-only calls and need build tags or a Windows path.
- **The session host conformance suite doesn't exist yet.** Slice 2 creates it against tmux. Its Windows run needs a child program for the pane that Windows can start, and it runs on a runner whose jobs are elevated.
- **The runner:** `windows-2025` is Windows Server 2025, `10.0.26100`, the same build as the spec's minimum Windows 11 24H2. Git 2.56.1 with Git Bash, Go 1.26.11 (1.25, 1.26 and 1.27 cached), Python 3.12, jq 1.8.2. No tmux and no GNU make. Free on this repo, which is public.

## The fakes and seams

| Fake or seam | How it's built today | Used by the short suite? | Runs on Windows? | What it would take |
| --- | --- | --- | --- | --- |
| Fake harnesses `claude`, `codex`, `copilot` (`e2e/fakeharness/`) | One 1,438-line `/bin/sh` script, `fake.sh`; the three names are git symlinks to it. It needs `jq`, `python3`, `git`, `curl`, `stty`, `sed`, `awk`, and calls `tmux` 26 times (the `hook` cue sets `@admiral-state` with `tmux set -p`). | Yes: `internal/commodore`, `crewapi/draft`, `launchorders/commodore`, `probes/judge`, `probes/restricted`, `routines/standingorders` run it by absolute path, headless (`-p`) or as a judge. | No. Extensionless script; the symlinks check out as plain text files unless git's `core.symlinks` is on; the `hook` cue needs tmux. | Headless and judge uses: a `.cmd` or `.exe` launcher that runs `fake.sh` under Git Bash, or a Go fake. Pane uses: the `hook` cue would need to go through `admiral hook` and `ADMIRAL_PANE` (the spec's slice 2) instead of tmux. Or keep these tests off Windows. |
| Cue language | Interpreted line by line by `fake.sh` | Through the harness fake above | Only as far as `fake.sh` runs | Comes with whatever form the harness fake takes. `menu` needs `python3` (the runner has `python`, 3.12; whether `python3` resolves needs a check). |
| `fakemenu.py` (Claude's AskUserQuestion menu) | Python script run in a tmux pane | No: `internal/ships/answer_batch_test.go` uses it through `newPaneRunning`, which skips under `-short` | Python runs, but the test needs a pane | Nothing for the short suite. |
| Fake `gh` (`e2e/testdata/fakegh/gh`) | 775-line `/bin/sh` script found on `PATH`, steered by `$FAKEGH_DIR`; uses `sed`, `git`, `jq`, `mktemp`, `sleep` | Yes: `internal/github/client_test.go`, `internal/sources/github_test.go` | No: `LookPath("gh")` won't find an extensionless file, and the spec has Admiral look for `gh` in `%ProgramFiles%\GitHub CLI` too | A `gh.cmd` or `gh.exe` beside it that runs the script under Git Bash, or a Go port. Also the server's Windows lookup order (registry `PATH`, then `%ProgramFiles%`) needs a seam so a test's fake wins. |
| Fake `tailscale` (`e2e/testdata/faketailscale/tailscale`) | 54-line `/bin/sh` script on `PATH`, steered by `$FAKETS_DIR` | Yes: `internal/tailscale/tailscale_test.go` (`fakeOnPath`, which joins `PATH` with a literal `:`) | No | The spec says it gets a Windows form only if a Tailscale test runs on Windows. Since `internal/tailscale` runs in the short suite, that is now a choice (see open questions). Fix the `:` to `os.PathListSeparator` either way. |
| Fake `gitleaks` (`e2e/testdata/fakegitleaks/gitleaks`) | `/bin/sh` script on `PATH` (not listed in `fakes.md`) | Yes: `internal/gitleaks/runner_test.go`, `internal/crewapi` import and publish helpers (which set `PATH` to `<fake>:/usr/bin:/bin`) | No | Same as `gh`. The crew helpers' hard-coded Unix `PATH` needs a Windows value. |
| Test order source (`e2e/testplugin/plugin.py`) | Python plugin | No (e2e only) | Not needed | Nothing. |
| Inline stand-ins written by unit tests | 48 test files write `#!/bin/sh` scripts to a temp dir and run them (heaviest: `probes` 8, `launcher` 7, `github` 6, `cli` 5, `ships` 4, `chat` 3) | Yes, wherever the test doesn't skip | No | Each needs a Windows form (a `.cmd`, or the test binary re-executing itself as the stand-in), or a `!windows` build tag. |
| Faked LAN (`cmd/admiral/listen_tcp_e2e.go`, `ADMIRAL_E2E_LAN_PORT`) | Go, in the `-tags e2e` build | No (only the e2e binary) | Pure Go; would run | Nothing for the short suite or conformance. |
| Other `-tags e2e` seams (`cmd/admiral/*_e2e.go`: push roots, routine clock, update check, station load, peers and lookup, VS Code lookup, outcome failure, stack remote) | Go, read from environment variables | No | Pure Go | Nothing now. They matter only for a Windows e2e suite, which the spec rules out. |
| Delay variables (`internal/delay`, `ADMIRAL_*` durations) | Go | Unit tests use clocks directly | Yes | Nothing. |
| Push test service (`internal/push/pushtest`) | Go, in-process TLS fake | Yes | Yes | Nothing. |
| `$ADMIRAL_HOME` isolation (`t.TempDir()`) | Go | Yes | Yes | Nothing, but see the DACL note below: files an elevated process creates are owned differently. |
| tmux rigs (`needTmux`, `newWakeRig`, `newHostRig`, `chatRig`, `recordingLauncher` and others) | Go helpers that start tmux on a private socket | Skip under `-short` | No tmux on the runner | Nothing for `-short`. They become the conformance suite's tmux side. |
| Session host conformance suite | Doesn't exist yet (slice 2) | — | — | Needs a pane child Windows can start (`cmd.exe`, `pwsh`, or a small Go test program; the ConPTY prototype drove `node` scripts) and a way to run the host unelevated, or an elevation seam, on an elevated runner. |

## What fails to compile today

`GOOS=windows go build ./...` fails in `internal/gitleaks`, `codexpane`, `crew`, `findings`, `moor`, `sessionhost`, `codexlive`, `capabilities` and `commodore`, on `syscall.Kill`, `SysProcAttr.Setpgid`, `syscall.Stat_t`, `syscall.Flock` and `syscall.O_NOFOLLOW`. This is the spec's slice 3 (the child-process helper, the save helper and straight swaps). `go test` can't run a package until it and its imports build.

These test files also use Unix-only calls and need a build tag or a Windows path: `internal/capabilities/version_test.go`, `cli/statusline_test.go`, `codexlive/codexlive_test.go`, `codexpane/codexpane_test.go`, `crew/shared_read_test.go`, `findings/findings_test.go`, `gitleaks/runner_test.go`, `harnessmodels/list_test.go`, `resources/resources_test.go`, `sessionhost/endharness_test.go`, `shipconv/codex_test.go`, `shipconv/codexlive_test.go`, `ships/drafting_follow_tmux_test.go`, `ships/findings_tmux_test.go`, `transcriptfs/copilot_test.go`.

Other Unix assumptions in the short suite, each a likely Windows failure: 52 test files call `os.Symlink`, about 25 check `Mode().Perm()`, and three tests run `sh` directly. `scripts/checks` runs the repo's `sh` lint scripts.

## Tests that need tmux or macOS but don't skip under `-short`

None. With `tmux` taken off `PATH` (`/opt/homebrew/bin` dropped, only `python3`, `git`, `node`, `npm` and `gh` linked back in), `go test -short -count=1 $(go list ./... | grep -v /e2e)` passed in every package on this Mac at `3955cba3`. The tmux helpers all check `testing.Short()` first. CI's `make check` runs this set on `ubuntu-latest` and was green on the last five pushes to `main`, so nothing in it needs macOS.

The real Windows gap is different: tests that need **a POSIX shell**, and they don't skip. They're listed in the table above.

## The `windows-2025` runner

From the [Windows Server 2025 image readme](https://github.com/actions/runner-images/blob/main/images/windows/Windows2025-VS2026-Readme.md), which [GitHub's runner reference](https://docs.github.com/en/actions/reference/runners/github-hosted-runners) maps `windows-latest`, `windows-2025` and `windows-2025-vs2026` to:

- **OS:** `10.0.26100 Build 33828`, image `20261123.321.1`. Build 26100 is the spec's minimum and the build that adds `ReleasePseudoConsole` ([ConPTY host research](https://github.com/jbuffin/admiral/blob/research/windows-conpty-host/docs/research/windows-conpty-host.md)), so inbox ConPTY is new enough by build number. It's the Server SKU's conhost, not the client's; the conformance suite's first Windows run is what shows whether it behaves the same.
- **Git:** 2.56.1. [`Install-Git.ps1`](https://github.com/actions/runner-images/blob/main/images/windows/scripts/build/Install-Git.ps1) installs it with `/o:PathOption=CmdTools` (Git and its optional Unix tools on `PATH`), `/o:EnableSymlinks=Enabled`, and doesn't set `core.autocrlf`. Git Bash is at `C:\Program Files\Git\bin\bash.exe`. MSYS2 is in `C:\msys64` but not on `PATH`.
- **Go:** 1.26.11 installed; 1.25.14, 1.26.11 and 1.27.4 cached. The readme marks no default. CI uses `actions/setup-go` with `go-version-file: go.mod`, so this doesn't matter.
- **Also present:** Python 3.12.10, jq 1.8.2, Node 22, PowerShell 7.6. **Absent:** tmux and GNU make (neither listed), so a Windows job runs `go test` directly, not `make`.
- **Size:** 4 CPUs, 16 GB RAM, 14 GB SSD for a public repo.
- **Elevation:** "Windows virtual machines are configured to run as administrators with User Account Control (UAC) disabled" ([runner reference](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)). Every process in the job is elevated.

### Cost

"The use of standard GitHub-hosted runners is free: In public repositories" ([Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions)). `jbuffin/admiral` is public, so a Windows job costs nothing. For a private repo the rate is $0.010 a minute for a 2-core Windows runner, against $0.006 for Linux and $0.062 for macOS, drawn from the plan's included allowance ($12 a month on Free). GitHub now bills in dollars per minute, not with a Windows multiplier.

## Things to settle on the first Windows run

These are facts the sources don't state; one CI run shows each.

- **Line endings.** The image doesn't set `core.autocrlf`, and the repo has no `.gitattributes`. If Git for Windows' installer default (check out CRLF) applies, every `sh` fake and every byte-compared `testdata` file gets CRLF, and `sh` scripts break on `\r`. A `.gitattributes` with `* text=auto eol=lf`, or `git config --global core.autocrlf false` before checkout, removes the question.
- **Symlinks.** `EnableSymlinks=Enabled` should make `actions/checkout` restore `e2e/fakeharness/claude` and its siblings as symlinks, and the elevated job can create them. If not, they're text files holding `fake.sh`.
- **Elevation and the spec's elevation gate.** `admiral serve` refuses to run elevated, and the DACL check expects a file to be owned by the user. On an elevated token, new files can be owned by `BUILTIN\Administrators` instead. Tests that start the server, the host or check a DACL need the spec's elevation seam, or they test the refusal path and nothing else.
- **ConPTY without a desktop.** Whether a pseudoconsole and its child behave the same inside a runner job as in a logged-on session.

## Open questions

1. **What form do the fakes take on Windows?** Three options, not decided here:
   - *Shims:* a `gh.cmd`, `tailscale.cmd`, `gitleaks.cmd` and `claude.cmd` beside each script that run it under Git Bash. Cheap, keeps one fake, but needs Git Bash on every Windows test machine and passes arguments through `cmd.exe` quoting.
   - *Go fakes:* port `fake.sh` (1,438 lines), fake `gh` (775) and the small ones to Go programs built for the test. Portable, and a large rewrite of fakes the Mac e2e also uses.
   - *Keep fake-driven tests off Windows:* a `!windows` build tag on the 13 files that use repo fakes and the 48 that write `sh` stand-ins. The behavior they check is platform-neutral and already runs on Ubuntu and the Mac; Windows runs only the `_windows_test.go` cases, the platform-neutral rules and conformance. Cheapest, and it matches "test each behavior once", but it leaves Windows-only process launching (finding `gh` under `%ProgramFiles%`, the child-process helper) to the `_windows_test.go` cases.
2. **Does the fake `tailscale` get a Windows form now?** The spec ties it to "a Tailscale test run on Windows", and `internal/tailscale` is in the short suite. Option 1's answer decides it.
3. **How do conformance and server tests run on an elevated runner?** Through the elevation seam the spec already plans, or by starting the host unelevated (for example a `LeastPrivilege` scheduled task, as hand validation does on the VM).
