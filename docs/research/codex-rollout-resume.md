# How Admiral can anchor and resume a Codex rollout

Research for [#1387](https://github.com/jbuffin/admiral/issues/1387), part F of P10 on [Map #1190](https://github.com/jbuffin/admiral/issues/1190). This note lists facts and a recommendation. It doesn't change code.

Codex version: `codex-cli 0.175.0` on this Mac (2026-12-10). Source read at tag [`rust-v0.175.0`](https://github.com/openai/codex/tree/rust-v0.175.0) (commit `e238de1`), and diffed against `main` at [`130db9f`](https://github.com/openai/codex/tree/130db9f78d580116ee3e23b9922af268735b281f). Nothing below changed between the two. Links point at the tag. **Verified** means run on this Mac against a throwaway `CODEX_HOME` with no login, so no model call was ever made. **From source** means read in the code, not run. Nothing was run on Windows.

## Summary

- **Every Codex hook payload carries `session_id` and `transcript_path`.** `SessionStart` sends exactly `{session_id, transcript_path, cwd, hook_event_name, model, permission_mode, source}`, with `source` one of `startup`, `resume`, `clear`, `compact`, `fork`. `session_id` is the thread id, and `transcript_path` is the rollout file named `rollout-<local time>-<thread id>.jsonl`. **Verified** on the Mac. The payload struct has no platform-specific code, so Windows should send the same fields with a backslash path. That's unverified on Windows.
- **`SessionStart` fires at the first turn, not at launch.** Codex queues the source when the thread is created and runs the hook inside the first turn, before the model request. The rollout file isn't written until then either. A TUI that's open but has never been sent a prompt has no hook and no file.
- **`codex resume` takes a thread id (a UUID), a thread name, or `--last`.** "UUIDs take precedence." Resume appends to the same rollout file under the same id, and its `SessionStart` has `source: "resume"` with the same `transcript_path`. **Verified.** An id with no rollout fails with `no rollout found for thread id …`. **Verified.**
- **You can't choose the id.** There's no flag, config key or environment variable for it. Ids are random UUIDv7s made inside Codex. Note that Admiral's `conversationID` regex accepts only v4.
- **The app-server tells you the id and path at once.** `thread/start` returns `thread.id` and `thread.path` (the precomputed rollout path) before any turn. `thread/loaded/list` lists the loaded ids, and `thread/resume {threadId}` reattaches or reloads. **Verified** for `thread/start`, `thread/loaded/list` and the path appearing only after the first turn. `codex exec --json` also prints `{"type":"thread.started","thread_id":…}` as its first line. **Verified.**
- **Recommendation:** for a TUI ship, take the anchor from the ship's own app-server, which Admiral already attaches to through `codexlive`, and treat the hook's path as a cross-check. Resume with `codex resume <id>` through `codex-pane`, and bind it from the start command the way Claude's `--resume` is bound. Crew boats that Admiral drives over the app-server (#1382) need no hook at all: the id comes back in Admiral's own `thread/start` response, and resume is `thread/resume {threadId}`.

## 1. What the hooks carry

- **Payload.** [`SessionStartCommandInput`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/hooks/src/schema.rs#L526) has `session_id`, `transcript_path` (nullable), `cwd`, `hook_event_name`, `model`, `permission_mode`, `source`. The sources are [`startup | resume | clear | compact | fork`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/hooks/src/schema.rs#L885). Every other command-hook input in that file also has `session_id` and `transcript_path`. The [official hooks docs](https://learn.chatgpt.com/docs/hooks) say the same: `session_id` is the "Current Codex session id" and `transcript_path` is the "Path to the session transcript file, if any".
- **Where the values come from.** [`run_pending_session_start_hooks`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/hook_runtime.rs#L174) fills `session_id` from `sess.session_id()` and `transcript_path` from [`hook_transcript_path()`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/session/mod.rs#L6571). That function returns the live thread's local rollout path and writes the file to disk ("materializes" it) first. It returns `None` for a thread store that isn't local and for an ephemeral thread, so `transcript_path` is `null` then.
- **When it fires.** The hook is called from the turn loop ([`turn.rs#L387`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/session/turn.rs#L387)): "Only the running turn consumes sources." So `SessionStart` runs when the first prompt is submitted, not when the TUI opens (from source). A ship launched with its order as the prompt gets the hook right away. A ship launched empty gets nothing until someone types.
- **Hook process environment.** The hook runs with a cleared environment, and then the session's snapshot is replayed into it ([`command_runner.rs#L521`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/hooks/src/engine/command_runner.rs#L521)). The thread id isn't put in the environment. `CODEX_THREAD_ID` is given to tool subprocesses only ([`exec_env.rs`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/exec_env.rs#L30)). **Verified:** the hook's env had only `CODEX_HOME` among `CODEX_*`.
- **Verified payload** (`codex exec --dangerously-bypass-hook-trust`, hooks set with `-c`):

  ```json
  {"session_id":"01a2622a-36f0-7ac1-bbd7-7cee05503ed6",
   "transcript_path":"<CODEX_HOME>/sessions/2026/12/10/rollout-2026-12-10T17-54-23-01a2622a-36f0-7ac1-bbd7-7cee05503ed6.jsonl",
   "cwd":"<work dir>","hook_event_name":"SessionStart","model":"gpt-6.2-sol",
   "permission_mode":"default","source":"startup"}
  ```

  After `codex exec resume <same id>`, the payload has the same `session_id` and `transcript_path`, with `"source":"resume"`. `UserPromptSubmit` carries the same two fields plus `turn_id`.
- **Hook trust.** Command hooks given with `-c` in a fresh `CODEX_HOME` didn't run from a plain `codex app-server` until trust was bypassed. The likely cause is hook trust, but that isn't confirmed. This doesn't affect Admiral's ships, whose hooks already run. It does matter for any probe in a throwaway home.
- **Subagents** get `SubagentStart`, not `SessionStart` ([`hook_runtime.rs#L150`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/hook_runtime.rs#L150)), so a subagent's thread never shows up as the ship's `SessionStart`.
- **Windows.** Nothing in `hooks/src/schema.rs`, `hook_runtime.rs` or the rollout path code is platform-specific, so the same fields should arrive. `transcript_path` would be a `C:\…\.codex\sessions\…` path. Unverified on Windows. See failure mode 8 for what Admiral would refuse.

## 2. How a conversation is named, and what the app-server exposes

### Rollout files

- **Path.** [`precompute_new_rollout_path`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/recorder.rs#L1668) gives `<CODEX_HOME>/sessions/YYYY/MM/DD/rollout-YYYY-MM-DDThh-mm-ss-<thread id>.jsonl`. It uses the **local** date and time at thread creation (`OffsetDateTime::now_local`). The path is fixed when the thread is created, but the file is deferred "until an explicit `persist()`" ([`recorder.rs#L884`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/recorder.rs#L884)).
- **First line.** It's a `session_meta` record. **Verified** keys: `session_id`, `id` (both the thread id for a root thread), `timestamp` (UTC, ms), `cwd`, `runtime_workspace_roots`, `originator`, `cli_version`, `source`, `model_provider`, `history_mode`, `git`, and so on. A fork adds `forked_from_id`, and a subagent adds `parent_thread_id`.
- **Resume reuses the file.** `RolloutRecorderParams::Resume { path }` opens the existing file for appending. **Verified:** after resume there were still only the original files. `thread/revert` is the one case that writes a new file (`…-<thread id>_<rollout id>.jsonl`, [`recorder.rs#L95`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/recorder.rs#L95)).

### The CLI

- `codex resume [SESSION_ID] [PROMPT]`: "Session id (UUID) or session name. UUIDs take precedence if it parses." Also `--last` (most recent, filtered by cwd unless `--all`) and the picker ([`cli/src/main.rs#L355`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/cli/src/main.rs#L355)). `codex exec resume` takes the same argument. **Verified** from `--help`.
- Lookup by id searches the `sessions/` tree under `CODEX_HOME` by file name ([`find_thread_path_by_id_str`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/list.rs#L1529)), with help from the state DB. An explicit id isn't filtered by cwd.
- The TUI resumes through the app-server with `thread/resume { threadId }` ([`app_server_session.rs`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/tui/src/app_server_session.rs#L3098)). This works the same way with `--remote`, which is how Admiral's ships run.
- **Cwd prompt.** If the current directory differs from the session's, the TUI asks which directory to use ([`resolve_cwd_for_resume_or_fork`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/tui/src/session_resume.rs#L84)). `tui.resume_cwd = "session" | "current"` ([`config/src/types.rs#L1121`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/config/src/types.rs#L1121)) skips the question. `codex-pane` already keeps `tui.*` overrides on the TUI only.

### The app-server (JSON-RPC v2)

- **`thread/start`.** [`ThreadStartParams`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-protocol/src/protocol/v2/thread.rs#L64) has no id field. The response's `thread` ([`Thread`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-protocol/src/protocol/v2/thread_data.rs#L205)) carries `id` ("Codex-generated thread IDs are UUIDv7"), `sessionId`, `cwd`, `parentThreadId`, `ephemeral`, and `path` ("[UNSTABLE] Path to the thread on disk"). The server fills `path` from `loaded_thread.rollout_path()` ([`thread_processor.rs#L7078`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/request_processors/thread_processor.rs#L7078)). That's the precomputed path, returned before the file exists.
- **`thread/started`** is sent to the connections attached to the thread (the starter), not to every client ([`outgoing_message.rs`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server/src/outgoing_message.rs)). A second client has to ask with `thread/loaded/list` instead.
- **`thread/loaded/list`** returns the ids loaded in memory ([`ThreadLoadedListResponse`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-protocol/src/protocol/v2/thread.rs#L1801)). Subagent threads are loaded too, so filter them out by `parentThreadId`.
- **`thread/resume`.** [`ThreadResumeParams`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/app-server-protocol/src/protocol/v2/thread.rs#L379): "If thread_id identifies a running thread, app-server rejoins that thread." For a thread that isn't running, it loads the thread from disk by id, or by `path` (experimental). "Prefer using thread_id whenever possible." The response carries the same `Thread`, path included.
- **Verified** with a stdio app-server: `thread/start {cwd}` returned id `01a26229-d73c-7480-930c-3d7602b04e76` and the path `…/sessions/2026/12/10/rollout-2026-12-10T17-53-58-01a26229-….jsonl`. The file did **not** exist after `thread/start`, and it existed after one `turn/start`. `thread/loaded/list` returned `["01a26229-…"]`.

## 3. Choosing or learning the id at launch

| Approach | Works? | Notes |
|---|---|---|
| A flag, config key or env var that sets the id | **No** | `codex --help`, `resume --help` and `exec --help` have none. The id comes from [`default_thread_id_generator`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/core/src/thread_manager.rs#L179) → [`Uuid::now_v7()`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/protocol/src/thread_id.rs#L30), which is `pub(crate)`. Same on `main`. |
| Predict the rollout path | **No** | The path holds the random id and the local time of thread creation. |
| Per-ship `CODEX_HOME` | Narrows the search, doesn't name the id | With a home of its own, every root rollout in it belongs to that ship. That's how Admiral's fleet chat already works (`launcher.ChatCodexHome`). For ships it would cut them off from the engineer's sessions, rules and trust, which is a larger change. |
| `codex exec --json` | **Yes**, for exec | The first line is `{"type":"thread.started","thread_id":"…"}` ([`ThreadStartedEvent`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/exec/src/exec_events.rs#L40)). It's emitted before the turn. Verified. |
| App-server `thread/start` | **Yes** | `thread.id` and `thread.path` come back in the response, before any turn. Verified. |
| Ask the ship's own app-server | **Yes**, for TUI ships | Every Codex ship runs `admiral codex-pane`: a per-ship `codex app-server` on a private socket with the TUI on `--remote` (`internal/codexpane`). `internal/codexlive` already connects, calls `thread/loaded/list`, picks the TUI's thread and calls `thread/resume {threadId}`. That response's `thread.id` / `thread.path` / `thread.cwd` are the anchor, and they're there before the first prompt (from source and the verified `thread/start` behavior; not run against a TUI). |
| First `SessionStart` hook | **Yes**, at the first turn | That's what Admiral records today (`transcriptCall`, `rolloutsCall` in `internal/cli/hook.go`). |

### Finding a rollout after the fact

If neither the server nor a hook recorded it, a rollout can be matched from its `session_meta` line:

1. List `<ship CODEX_HOME>/sessions/YYYY/MM/DD/` for the local dates from the ship's launch on. Take `rollout-*.jsonl` files whose name timestamp is at or after launch, allowing a second of slack.
2. Read only the first line. Require `type == "session_meta"`, `payload.id` equal to the id in the file name, `payload.cwd` equal to the ship's directory, no `parent_thread_id` or `forked_from_id`, and `payload.timestamp` (UTC) at or after the launch time.
3. Accept only a **single** match. The engineer, another ship or a crew boat can run Codex in the same worktree within seconds. Two candidates mean refusing, not guessing.

It's a fallback, not an anchor. The match rests on cwd and time, which another Codex in the same directory can also satisfy.

## 4. Failure modes

1. **No turn, no rollout.** Until the first prompt there's no file and no `SessionStart`. `codex resume <id>` then fails with `no rollout found for thread id …` (verified). An anchor taken from the app-server is a promise of a path, so resume should only be offered once the file exists.
2. **`/new`, `/clear`, `/fork` and a picker resume inside the TUI** switch the ship to another thread with another id. `SessionStart` fires again with `startup`, `clear`, `fork` or `resume`. The anchor has to follow the ship's current root thread, and Admiral's `@admiral-rollouts` list and `codexlive`'s `Prefer` already track it. Resume should take the latest one.
3. **The cwd changed.** A relaunch in another directory makes the TUI ask "which directory", which blocks an unattended ship. Pass `-c tui.resume_cwd="session"`, or relaunch in the same checkout.
4. **A different `CODEX_HOME`.** Lookup is per home. If the dock's `CODEX_HOME` changed between launch and resume, the id isn't found.
5. **Compression.** Rollouts idle for 7 days get compressed to `.jsonl.zst` ([`compression.rs#L371`](https://github.com/openai/codex/blob/rust-v0.175.0/codex-rs/rollout/src/compression.rs#L371)), and Codex expands them again on resume. The feature `local_thread_store_compression` is "under development, false" (verified with `codex features list`). If it ever turns on, a stored `.jsonl` path can vanish while resume by id still works. So key on the id, not the path.
6. **Ephemeral or non-local threads** have `transcript_path: null` and nothing to resume.
7. **The pane can write its own options.** As with today's `bindRecorded` comment, a hook-written path is only as trustworthy as the pane. The app-server's answer is Codex's own word, but it comes over a socket the same user could replace. Fencing reads to `<CODEX_HOME>/sessions/` (`transcriptfs`) stays necessary.
8. **Windows paths.** `sessionhost.ValidCrewTranscriptPath`, and so `RolloutPathOK`, refuse `\`. A Windows `transcript_path` would be dropped by `rolloutsCall` and `crewTranscriptCall`, though `ValidTranscriptPath` alone accepts it. `codex-pane` is also Unix-socket only. All unverified on Windows.
9. **Id format.** `launcher.conversationID` requires a v4 UUID, and Codex ids are v7. `transcriptfs.sessionFile` is version-agnostic. `SessionIDFor` reads the whole base name as the id, so a Codex `rollout-<ts>-<uuid>.jsonl` doesn't parse. Admiral needs a Codex form that takes the trailing UUID, as `codexlive.rolloutThread` does.

## 5. What Admiral would change (P10 part F)

### Anchor a new Codex ship

- **Primary: the app-server.** When `shipconv`'s observer connects through `codexlive.Connect`, keep the `thread/resume` answer's `thread.id`, `thread.path`, `thread.cwd` and `parentThreadId` (`Conn.Resume` already holds the raw bytes). Store them in Admiral's own state, not in a pane option. The anchor is the root thread whose `cwd` is the ship's directory. This works before the first prompt and needs no hook.
- **Cross-check: the hook.** In `bindRecorded` (`internal/shipconv/shipconv.go`, the `harness == "codex"` branch), stop taking any hook-written source. Accept a `SessionStart` path only if (a) it resolves under `<CODEX_HOME>/sessions/` (as now), (b) its trailing UUID equals the anchored id, or the id `codexlive` was last told the TUI moved to, and (c) its `session_meta` `id` and `cwd` agree. Set `w.id` to that id, which Codex leaves empty today.
- **Without a live server** (Admiral restarted after the ship ended): fall back to the `@admiral-rollouts` list and then the single-match search in §3.

### Resume a Codex ship

- **`internal/launcher/conversation.go`.** In `checkResume`, allow `harness == "codex"` with a UUID of any version. Check that `<dock CODEX_HOME>/sessions/**/rollout-*-<id>.jsonl` exists through `transcriptfs` (Codex resolves the id itself, but refusing early beats a pane that prints an error). Refuse `fork` there.
- **`conversationAnchor` for Codex** emits `resume <id>`, a subcommand placed before the other args rather than a flag, plus `-c tui.resume_cwd="session"`. It records the found path as `"<ns> launch <path>"`, like Claude. `codex-pane` passes `resume <id>` through to the TUI, which sends `thread/resume {threadId}` to the ship's own server.
- **`choosesSession` / `transcriptfs.StartedSession` for Codex** recognize the `resume <uuid>` subcommand in the start command (and `fork`, `--last` and the picker as "the launch chooses a session"). That way the resumed ship binds from its start command, exactly like Claude's `--resume`.
- A **new** Codex ship still has no id in its start command. Its binding is the app-server anchor above.

### Crew boats behind the app-server (#1382)

- This is simpler: Admiral is the client. It calls `thread/start` and records `result.thread.id` (and `path`) as the boat's anchor at once. That's Admiral's own request, so there's no pane option to trust. The file appears at the first `turn/start`.
- To resume, call `thread/resume { threadId }` on a server running with the same `CODEX_HOME`. Prefer the id to `path`, which is experimental and "[UNSTABLE]".
- `locateCrew`'s "a rollout's path names no session" note goes away: the boat's id is known, and its path is checked against it.

## Unverified

- Anything on Windows: hook fields, path shape, resume.
- That `SessionStart` waits for the first prompt in the **interactive TUI**. This is from source (`turn.rs`) and fits the app-server probe. Only `exec`, which always has a prompt, was run with hooks.
- That `codexlive`'s `thread/resume` answer carries `thread.path` on a TUI ship before the first prompt. From source plus the `thread/start` probe; not run against a TUI.
- `codex resume <id> --remote unix://…` from a TUI, end to end. Only `codex exec resume` was run.
- The exact cause of hooks not firing from a plain app-server in a fresh `CODEX_HOME` (probably hook trust).
