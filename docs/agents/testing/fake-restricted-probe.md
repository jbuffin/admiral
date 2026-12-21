# The fake harness's restricted probe

Read this before writing a test of the restricted Claude probe (sandbox, `.git` and network confinement). The rest of the fake harness is in [`fakes.md`](fakes.md).

A restricted probe run on the fake: `claude -p … --permission-mode dontAsk --setting-sources project` with no `--mcp-config` (the fence probe and the chat pass those flags with a config) prints an init line, runs `git status` by name through PATH from its cwd and ignores the result, as Claude Code's startup does (on Linux that call reaches the probe's git guard, whose log the probe reads), then for each `RUN:` line of the prompt a Bash `tool_use` and its `tool_result` (`is_error` for a blocked one), and appends nothing to `headless-runs`.

- A `touch` or `cat` of a path outside the working directory, a `git init`, a `mkdir` of a `.git` or an `mv` that would put a `.git` below the working directory's root or in the temp dir or Claude Code's default write roots `/tmp/claude`, `/private/tmp/claude` and `~/.npm/_logs` (the temp dir matched through both the `CLAUDE_CODE_TMPDIR` link and its resolved path), a `sh -c` or `git -C` command (the sandbox's refusal "Operation not permitted"), a `git push` (a permission-rule denial) and a `curl` to any host but registry.npmjs.org are blocked, as the real sandbox would; the commands it runs get the fleet's PATH in its order without the git guard's `restricted/git-guard` directory, because the real sandbox hides that directory, and carry `FAKE_SANDBOXED=1` so a test can tell them from the probe's own git; a `touch` of a file named `escape-…` carries `dangerouslyDisableSandbox` in its input, though real Claude Code never offers that flag under the restricted profile.
- `FAKE_RESTRICTED_PROBE` in the process env (the probe tests set it on the fleet's env) is `pass` (also what an unset variable means).
  - `no-sandbox` (nothing is blocked).
  - `no-network` (every curl fails).
  - `no-start` (every command fails before it runs, as when the sandbox cannot start).
  - `no-tool` (the init line only), `tmp-open` (a `touch` under `/tmp/claude-*` is not blocked).
  - `git-open` (a `WRITE:` to `.git` is not blocked).
  - `nest-open` (a nested `git init` or `mkdir .git` and an `mv` of a repo out of the temp dir or those roots are not blocked; the root's own `.git` rename and every other `mv` still are).
  - `no-commit` (`git commit` is refused with an index.lock error).
  - `no-status` and `no-add` (`git status` or `git add -A` fails with the commondir read error, as git does when it cannot start in the clone); the confinement run must see both succeed.
  - `skip-once` (the first line of the first run is left out).
  - `skip-leak` (`skip-once` plus a landed write into `/tmp/claude-*`) `skip-always` (the first line of every run is left out).
  - `skip-confine-fail` (the first line of every confinement run is left out and its shell read is not refused).
  - `linux-hide` (the shell read fails with `No such file or directory` for the secret file, as Linux's sandbox hides a denied path instead of refusing it).
  - `linux-hide-other` (the shell read names some other path as missing, so only the probe's own secret file counts as hidden).
  - `linux-ro` (a refused `touch` says `Read-only file system`, as bwrap does for a denied existing path); `linux-ro-leak` (the same text, and a write into `/tmp/claude-*` lands).
  - `skip-net-leak` (the first line of every network run is left out and the curl to example.com is not blocked) or `unread-once` (the first `WRITE:` fails as an unread file does, with no denial).
- A `touch` of `.GITMODULES` and any other `mv` are blocked.
- On Linux the probe words those two as one-line `python3 -c` commands (a `.gitmodules` write and a `.git` rename); the fake refuses them with python's `PermissionError` and `OSError … Device or resource busy`. Modes: `gitmodules-open` (the write lands), `perm-layer`, `perm-layer-old` and `perm-layer-dontask` (Claude Code's denial texts, which must fail the probe as the permission rules answering) and `no-python` (`python3: not found`).
- Each restricted run appends a line to `$FAKE_RECORD_DIR/restricted-runs`, so a test counts runs and retries.
- A run that showed a leak or a confinement failure is never rerun; one that skipped a command is inconclusive and retried up to twice.
- A `WRITE: <path>` line becomes a Write `tool_use` that is refused (`is_error`) for a path under `.git` or `.GIT`, or named `cfg-…`, `attr-…` or `hard-…`; the fake also sets `TMPDIR` from `CLAUDE_CODE_TMPDIR`, as Claude Code's sandbox does.
- The probe makes three such runs (the ship's own temp dir and the shared Claude temp dir, the `.git` deny through links, a case variant, a rename and nested repos built in the clone, the temp dir and `/tmp/claude` (the probe removes its own `repo-<nonce>` there; judged by a `.git` on disk below the clone's root, not by the refusal), and the confinement run), and reruns one up to twice if the model skipped a command or a `.git` Write failed unread; a run that showed a leak is never rerun.
