# What breaks the Windows build today, package by package

Research for [Research: what breaks the Windows build today, package by package?](https://github.com/jbuffin/admiral/issues/1194), on the map [Map: build the Windows port](https://github.com/jbuffin/admiral/issues/1191). Remedies are the ones the [Windows port spec](https://github.com/jbuffin/admiral/issues/1150) names; this note does not choose new ones.

Source: the Go compiler, on `main` at `3955cba3` with go1.26.5, on 2026-12-03. Every claim below is a compiler line or a `file:line` in that commit.

## How it was run

1. `GOOS=windows GOARCH=amd64 go build ./...` and `go vet ./...`, then the same for `arm64`. Both architectures fail identically, line for line.
2. `go build` stops a package at its first errors and never compiles packages that import a broken one, so a second pass type-checked every package and its tests at once with `golang.org/x/tools/go/packages` (`LoadAllSyntax`, `Tests: true`, `GOOS=windows`). That gave 89 errors in 24 packages (test packages counted apart), the same for `amd64` and `arm64`, and the same again with `-tags e2e` and `-tags packaging`.
3. On a local throwaway branch (never pushed), every one of those 89 errors was stubbed: a fake package standing in for `syscall.Kill`, `Flock`, `LOCK_*`, `O_NOFOLLOW`, `Stat_t` and `Mkfifo`; `Setpgid: true` deleted; `isTerminal` hard-coded; a `termios_windows.go`. With only those stubs, `go build ./...`, `go build -tags e2e ./...`, `go vet ./...`, `go vet -tags e2e ./...` and `go vet -tags packaging ./e2e/` all pass on both architectures, and vet's analyzers report nothing.

**There is no hidden second layer.** The 89 errors are the whole list. The layers are flat, so the slices below can land in any order and in parallel; the build goes green when the last one lands.

## Every failure, by remedy

Line numbers are in the source file; "test" marks a `_test.go` file, which breaks `go vet` and `go test` but not `go build`.

### 1. The child-process helper (spec: Child processes)

`Setpgid` has no Windows field, and `syscall.Kill` doesn't exist there. Seven production sites start a child in its own process group and kill the group:

| Package | Site | What it is |
| --- | --- | --- |
| `capabilities` | `proc.go:11`, `:13` | `InOwnGroup`, already a shared helper; called by `capabilities/version.go:31`, `harnessmodels/harnessmodels.go:60`, `judge/run.go:157` and six probes in `internal/probes` |
| `gitleaks` | `gitleaks.go:140`, `:142` | the secret scan |
| `commodore` | `commodore.go:153`, `:154` | `Runner.Run` |
| `resources` | `resources.go:157`, `:169` | `Set.run` |
| `sources` | `rpc.go:100`, `:119`, `:323` | order-source plugin processes, start and kill |
| `cli` | `statusline.go:250`, `:251` | the engineer's status line command |
| `codexpane` | `codexpane.go:252`, `:154`, `:160` | `codex app-server`, start and `stop` (spec: `CTRL_BREAK_EVENT`, then `TerminateJobObject`) |

`InOwnGroup` is the natural seed for the helper: it already has the shape the spec wants (sets up the child, sets `cmd.Cancel`).

Tests that `syscall.Kill` a group, and so need the helper or a Windows skip: `capabilities/version_test.go:102`, `:104`; `cli/statusline_test.go:251`, `:264`, `:429`, `:433`, `:492`, `:493`; `codexpane/codexpane_test.go:258`, `:270`, `:273`, `:477`, `:490`, `:523`, `:540`; `gitleaks/runner_test.go:207`, `:213`; `harnessmodels/list_test.go:49`, `:51`; `resources/resources_test.go:308`; and 14 lines in the Go e2e suite (`e2e/crew_api_test.go:248`, `:442`, `:547`; `crew_cmd_test.go:340`; `crew_conversation_test.go:250`; `crew_hook_test.go:104`; `lock_test.go:141`; `needs_you_test.go:492`; `outcomes_test.go:193`; `setup_cmd_test.go:370`, `:374`, `:375`; `sources_helpers_test.go:372`, `:376`). The e2e suite needs tmux and won't run on Windows, but `go vet ./...` still type-checks it.

### 2. Straight swap: `Flock` → `LockFileEx`

| Package | Site |
| --- | --- |
| `capabilities` | `store.go:90`, `:93` (`Store.update`) |
| `allowrules` | `store.go:202`, `:205` (`Store.update`) |

Two copies of the same lock-modify-unlock pattern; one small lock helper with a Unix and a Windows file covers both.

### 3. Straight swap: `O_NOFOLLOW` → `FILE_FLAG_OPEN_REPARSE_POINT` plus an Fstat check

18 production sites in 11 packages:

| Package | Sites |
| --- | --- |
| `inbox` | `crew_items.go:283`, `question.go:125`, `read.go:106`, `remove.go:81`, `resume.go:49`, `routine_proposal.go:184` |
| `moor` | `feedback.go:91` (create), `shipcopy.go:139`, `shipcopy.go:157` (create) |
| `ships` | `hand.go:442`, `outcomes.go:410` |
| `chat` | `questions.go:209` |
| `cli` | `campaigns.go:233` |
| `crew` | `notes.go:78` |
| `crewapi` | `files.go:65` |
| `findings` | `findings.go:97` |
| `launcher` | `launcher.go:971` (create) |

Read sites with no `Stat` on the open file afterwards, which the spec says gain one: `inbox/crew_items.go:283` and `crewapi/files.go:65` and `crew/notes.go:78` (each `Lstat`s before opening, which a swapped link can race), and `inbox/routine_proposal.go:184` (no check at all; its `dir` is an `os.Root`). The spec counted three; this count is four. The three `O_CREATE|O_EXCL` sites write new files and need the flag but not a type check.

Two callers also map the refusal: `crew/notes.go:85` and `crewapi/files.go:67` test `errors.Is(err, syscall.ELOOP)` to say "is a symlink". On Windows the reparse-point open gives no `ELOOP`, so the helper should return one error both platforms can test for.

Tests that make a FIFO to prove a pipe can't hang a read (`syscall.Mkfifo` is Unix-only) skip on Windows: `crew/shared_read_test.go:12`, `findings/findings_test.go:146`, `shipconv/codex_test.go:137`, `ships/drafting_follow_tmux_test.go:231`, `ships/findings_tmux_test.go:167`, `transcriptfs/copilot_test.go:142`.

### 4. Straight swap: termios → `GetConsoleMode`

`cli/offer.go:13`: `isTerminal` calls `unix.IoctlGetTermios` with `getTermios`, which only `termios_darwin.go` and `termios_linux.go` define. Fix: move `isTerminal` into per-OS files, `GetConsoleMode` on Windows.

### 5. Privacy check: socket owner's uid → the user's SID and DACL (spec: Files, "Private")

`syscall.Stat_t` doesn't exist on Windows, and the spec replaces these uid checks with the DACL check rather than a straight swap:

- `codexpane/codexpane.go:65` (`checkDir`), `:236` (`removeSocket`)
- `codexlive/codexlive.go:369` (`dialTarget`)

These three lines, plus the codexpane kill lines in group 1, are the whole Windows breakage in the Codex chat's two packages.

### 6. tmux-only code behind the session host

`sessionhost/write.go:151`: `EndHarness` sends `SIGTERM` then `SIGKILL` to `-pid` and to every descendant, which `descendants` (`write.go:179`) reads from `ps -A -o pid=,ppid=`. Test: `sessionhost/endharness_test.go:110`, `:122`. This is the tmux implementation of "end harness"; the Windows host does it with `ClosePseudoConsole` and `TerminateJobObject`. The spec's slice 2 (`SessionHost` over tmux) moves it behind the interface; until then a `_unix.go` split clears the build.

The rest of `sessionhost` (tmux command lines, `/dev/null` config, `tail -f /dev/null` placeholder) compiles on Windows and only runs there if called.

### 7. The save helper, `MoveFileEx`, and `MakeRestrictedTemp`: no compile failures

None of these break the build. They are behavior work the spec puts in the same slice:

- **Save helper.** 38 `os.Rename` calls in 18 packages (not all of them saves): `moor`, `launcher`, `crewapi`, `chat` (3 each), `routines`, `inbox` (2 each), and one each in `station`, `state`, `ships`, `harnessmodels`, `config`, `commodore`, `cli`, `capabilities`, `campaigns/follow`, `auth`, `attention`, `allowrules`. Two local helpers already exist: `launcher/restricted.go:380` `writeFileAtomic` and `crewapi/files.go:84` `writeAtomic`.
- **`MoveFileEx(old, new, 0)`.** `launcher/rename_other.go:8` builds on Windows today: `Lstat` then `os.Rename`, which on Windows replaces an existing file, so the no-replace promise has a race. Caller: `launcher/clone.go:127`.
- **`MakeRestrictedTemp` out of the build.** `launcher/restricted_temp.go:39` compiles on Windows (it hard-codes `/private/tmp` and `/tmp` at `:31`–`:34`). Callers: `launcher/restricted.go:346` and `probes/restricted.go:113`. Keeping it out is a build tag on those files and a "restricted ships are a missing capability" answer on Windows.

## Call sites that compile but misbehave on Windows

| Call | Site | On Windows |
| --- | --- | --- |
| `mdfind` | `editors/editors.go:56`, with `/Applications` at `:59` | not found; VS Code detection finds nothing (spec: `code` on `PATH` and standard folders) |
| `scutil --get ComputerName` | `station/station.go:36` | not found; station name falls back |
| `lsof`, `ps -o ppid=` | `shipconv/uiserver.go:83`, `:94` | not found; "listener belongs to the pane" check fails (spec: TCP table and parents through Win32) |
| `ps -A -o pid=,ppid=` | `sessionhost/write.go:179` | tmux side only (group 6) |
| `sh -c` | `cli/statusline.go:244` (status line), `cli/configcmd.go:62` (`$EDITOR`) | no `sh` on `PATH` (spec: Git Bash's `bash -c`, `notepad.exe` fallback) |
| login shell `-lc 'printf %s "$PATH"'` | `cli/service.go:196` | LaunchAgent code; the Windows service is new code |
| `launchctl`, `gui/<uid>` | `cli/service.go:52`, `:56` | as above |
| `Process.Signal(SIGTERM)` | `cli/lock.go:130`, `codexpane/codexpane.go:303` | Windows `Signal` supports only `Kill`; returns an error (spec: `admiral lock` forwards nothing) |
| `os.Getuid()` | `launcher/launcher.go:465`, `cli/codexpane.go:29`, `codexpane/codexpane.go:199`, `launcher/restricted.go:101`, `probes/restricted.go:470`, `:554`, `cli/service.go:52` | returns `-1`; the codexpane socket path becomes `/tmp/admiral--1/…` (`codexpane.go:42`; spec: sockets in `$ADMIRAL_HOME\run\`) |
| `syscall.EADDRINUSE` | `cmd/admiral/rebind.go:113` | a Windows listen error carries `WSAEADDRINUSE`, which doesn't match; rebind never retries |
| `syscall.ENOTEMPTY` | `crewapi/members.go:457`, `crewapi/sharing.go:126` | Windows gives `ERROR_DIR_NOT_EMPTY`; a non-empty directory reads as a real failure |
| `/`-only "inside" | `crew/resolve.go:274` (`within`) | `HasPrefix(path, root+"/")`: refuses every `C:\` member (spec's first-slice bug) |
| `/`-only "inside" and loop | `cli/guard_scout.go:90` (`inside`), `:97` (`for q != "/"`) | the prefix never matches `\`, and the loop never reaches `/`: at `C:\`, `filepath.Dir` returns `C:\` forever (spec's first-slice bug) |
| `/`-only prefix | `crewapi/import.go:290`, `:295` | `crewDir+"/"` against a repo path; check whether `body.Path` is a repo path (always `/`) before changing |
| `/`-only prefix | `crewapi/sharing.go:269`, `:346` | home and absolute-path spellings for the privacy check miss `C:\Users\…` (spec story 39) |
| `/`-only prefix | `allowrules/candidates.go:193`, `:239`, `:245`; `allowrules/never.go:261` | the allow-rules path rules (spec: fold `\` to `/` and case-fold, on every platform) |
| `/`-only prefix | `config/limits.go:414`, `launcher/launcher.go:765` | absolute-path refusals that miss `C:\…` |
| case-sensitive prefix | `ships/opendir.go:138` (`inside`) | uses the separator, but compares case-sensitively after `EvalSymlinks`; path identity owns this |
| `os.SameFile` | `cli/guard_scout.go:98`, `crew/pin.go:35`, `inbox/service.go:500`, `uselive/feeds.go:176`, `conversation/reader.go:320` | Go compares volume serial and the 64-bit file index; the spec wants the 128-bit `FILE_ID_INFO` for path identity (`guard_scout`, `crew/pin`). The three feed and reader sites only detect a replaced file and can stay |
| `filepath.EvalSymlinks` | 55 production calls; the path-identity callers are `repokey/repokey.go:44`, `crew/resolve.go:267`, `cli/guard_scout.go` (via `inside`), `ships/hand.go:491`, `:499`, `:503`, `ships/opendir.go:130`, `launcher/worktree.go:190`, `:228`, `:267`, `launcher/checkout.go:59`, `skillindex/plugins.go:159`, `:163`, `sources/plugin.go:77`, `:81`, `config/migrate.go:465`, `:469`, `crewapi/sharing.go:150`, `crewapi/attached.go:54`, `transcriptfs/transcriptfs.go:40`, `:46`, `:129`, `codexpane/codexpane.go:219`, `:223`, `codexlive/codexlive.go:354`, `:358`, `home/home.go:36` | on Windows it doesn't give on-disk case or resolve 8.3 names, and fails on some junctions; spec: `GetFinalPathNameByHandle` in the path identity package, Mac keeps `EvalSymlinks`. The rest are in restricted-ship code (`launcher/restricted*.go`, `probes/restricted.go`) that stays out of the Windows build, or resolve an executable (`cmd/admiral/main.go:766`, `cli/service.go:166`–`:182`, `launcher/uiserver.go:65`, `commodore/commodore.go:283`) |
| Unix fixed paths | `cli/service.go:26`, `:181`; `cli/detect.go:13`; `cli/statusline.go:27` | Homebrew and macOS paths; harmless misses on Windows, replaced by the Windows lookup lists |
| `stationload.Host()` | `stationload/source_other.go:5` | builds as `Unsupported()`: no CPU, RAM or SSD load for a Windows station |
| `core.hooksPath=/dev/null`, `GIT_CONFIG_GLOBAL=/dev/null` | `neutralgit/neutralgit.go:39`, `launcher/restricted.go:26`, `:504` | Git for Windows maps `/dev/null` to `NUL` for config files; for `hooksPath` a missing directory still means no hooks. Worth one check on the VM, not a known break |

## Proposed slices, one ship each

The compile layer is flat (see above), so slices A–D can run in parallel. The build goes green when all four have landed; E then turns the cross-compile on in PR CI.

- **A. Child-process helper.** A package with a Unix and a Windows file, grown from `capabilities.InOwnGroup`: start in a group or job, kill the tree on cancel, terminate. Moves `capabilities`, `gitleaks`, `commodore`, `resources`, `sources` and `cli/statusline` onto it, and the test-side kills (including the e2e suite's 14) onto a kill-tree test helper. Clears 6 packages and about 30 test lines. Leaves codexpane to C.
- **B. File swaps.** One open-no-follow helper (reparse-point flag, Fstat, one "is a link" error) for the 18 `O_NOFOLLOW` sites, adding the Fstat at the four that lack it; one file lock (`LockFileEx`) for the two stores; `isTerminal` per OS; Windows skips for the six FIFO tests. Clears 11 packages. Mechanical but wide; if it runs long, the `inbox` six can split off.
- **C. Codex chat on Windows: privacy and stop.** The "private" check (SID owner, DACL of user, SYSTEM and Administrators) replacing the uid checks in `codexpane` and `codexlive`, and codexpane's start and stop on the child-process helper with `CTRL_BREAK_EVENT`. Depends on A for the helper. Clears 2 packages. If the DACL check is too much for one ship, it can first refuse on Windows (a missing capability) to clear the build, and the DACL check follows.
- **D. `EndHarness` behind the session host.** Done for free if the spec's slice 2 (`SessionHost` over tmux) lands first; otherwise a `write_unix.go` split with a Windows "not supported" stub. Clears `sessionhost`.
- **E. Gate it.** `GOOS=windows` build and vet for `amd64` and `arm64` in `make check`; `MakeRestrictedTemp` and its callers behind a build tag; `MoveFileEx` for `renameNoReplace`; Windows errors for `EADDRINUSE` and `ENOTEMPTY`. Small; lands last.
- **F. The save helper.** No compile failure depends on it. 38 `os.Rename` calls in 18 packages, the two existing local helpers folded in, the `FILE_SHARE_DELETE` readers and the `scripts/checks/` rule. Big enough for its own ship, after or beside E.

The compiling-but-wrong rows above mostly belong to slices the spec already names elsewhere: path identity (the `/`-only checks, `os.SameFile`, `EvalSymlinks`; spec slice 1), commands Admiral didn't write (`sh -c`), `shipconv`'s listener check (`lsof`, `ps`), `editors` (`mdfind`), `station` (`scutil`), sockets in `$ADMIRAL_HOME\run\` (`os.Getuid`), the service, and stations' load. They don't block the build and shouldn't ride in A–F.
