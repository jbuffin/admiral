# Does a running Codex session pick up a changed rules file?

Research for [#1427](https://github.com/jbuffin/admiral/issues/1427), under [#1372](https://github.com/jbuffin/admiral/issues/1372). Context: [ADR 0046](../adr/0046-allow-rules-are-admirals-added-to-ships-at-launch.md) and `internal/allowrules/codex.go`, which writes `$CODEX_HOME/rules/admiral.rules`.

Version checked: codex-cli 0.175.0 (`codex --version` on this Mac, 2026-12-14). Source: [openai/codex](https://github.com/openai/codex) tag `rust-v0.175.0`, commit `e238de1b`, whose `codex-rs/Cargo.toml` says `version = "0.175.0"`. Line numbers below are from that commit.

## Answer

**No. Codex reads `*.rules` once, when a thread's session starts, and never rereads them for that thread.** Nothing watches the `rules/` folder. A new turn on a running thread uses the rules it started with. A **new thread** in the same `codex app-server` process does read the files again, because each new session loads them from disk. For a Codex boat in the TUI (one thread per process), a changed `admiral.rules` takes effect only at the next launch, so its card needs the "takes effect at the next launch" note.

## What the source shows

- **Loading happens once per session.** `Session` construction calls `ExecPolicyManager::load(&config.config_layer_stack)` and keeps the result as an `Arc<ExecPolicyManager>` in the session's services (`core/src/session/mod.rs` lines 837-877; stored at line 1167). It skips loading only for isolated sessions (managed policy only) and for child threads that inherit their parent's manager (`inherited_exec_policy`, line 854).
- **The loader reads the files from disk.** `load_exec_policy` (`core/src/exec_policy.rs` lines 775-809) lists `rules/*.rules` in every config layer's folder via `policy_files` and `collect_policy_files` (lines 749-773 and 1238 on), reads each with `fs::read_to_string` and parses them. `RULES_DIR_NAME` is used only in this file.
- **No reload path.** `ExecPolicyManager` holds the policy in an `ArcSwap` (lines 307-338). The only places that swap it (`self.policy.store`, lines 565, 611 and 640) add the one amendment the engineer approves in a prompt ("always allow this command", or a network rule), in memory and appended to `default.rules`. None rereads the folder.
- **Config reload skips rules.** `reload_user_config_layer` (`core/src/session/mod.rs` line 2704) and `refresh_runtime_config` (`core/src/session/config_refresh.rs` line 128) refresh plugins, skills, hooks and MCP state. Neither touches `exec_policy`.
- **No file watcher.** `core` doesn't depend on the `codex-file-watcher` crate. Its users are `exec-server` (capability discovery) and `app-server` (`fs_watch.rs`, the client-requested `fs/watch` API, and `skills_watcher.rs`). None of them mentions rules or the exec policy.
- **Sub-agents inherit, they don't reload.** `spawn_child_thread` (`core/src/thread_manager.rs` line 2518) passes the parent's `ExecPolicyManager` through, so a sub-agent sees the parent's rules as they were at the parent's start.
- **The TUI uses the same path.** The 0.175 TUI talks to an in-process app-server (`tui/src/app_server_session.rs`, `AppServerRequestHandle::InProcess`), so a TUI thread is the same `Session` with the same one-time load.
- **app-server warnings.** `thread/start` runs `check_execpolicy_for_warnings` again (`app-server/src/request_processors/thread_processor.rs` line 1612), which fits with new threads reading the files again.

## Probe

I ran the installed `codex` 0.175.0 binary as `codex app-server` over stdio JSON-RPC, with a throwaway `CODEX_HOME` in a scratch folder and a local mock Responses server, so no model was called and no real `CODEX_HOME` or fleet rules file was touched. The config was `approval_policy = "on-request"`, `sandbox_mode = "read-only"`, `approvals_reviewer = "user"`. On every turn the mock model asked for `exec_command` `echo probe-ok` with `sandbox_permissions: "require_escalated"`. That command needs an approval (`item/commandExecution/requestApproval`) unless a rule allows it. The driver declined every approval it got. The rule was `prefix_rule(pattern=["echo", "probe-ok"], decision="allow")` in `rules/admiral.rules`.

Adding the rule while running:

| Step | Result |
| --- | --- |
| 1. Thread A, no rules file | approval asked |
| 2. Write `admiral.rules`, new turn on thread A | **approval asked** (rule not seen) |
| 3. New thread B, same app-server process | ran without asking (rule seen) |
| 4. Another turn on thread A | **approval asked** (still not seen) |

Removing the rule while running:

| Step | Result |
| --- | --- |
| 1. `admiral.rules` present, thread A | ran without asking |
| 2. Delete the file, new turn on thread A | **ran without asking** (old rule still in force) |
| 3. New thread B, same app-server process | approval asked (deletion seen) |

So it works both ways: a running thread doesn't pick up an added rule and doesn't lose a removed one.

## What it means for Admiral

- **Codex crew boats (TUI, not behind the app-server yet, #1382):** a rule added or removed in `admiral.rules` reaches a boat only when it is next launched. A resume launches a new process, which loads the rules again. The card should say "takes effect at the next launch".
- **Ships behind `codex app-server`:** a rules change reaches only threads started after it. Turns on existing threads keep the old rules. For a running thread, an allow rule has to answer the approval request itself (as the grilling in [#1375](https://github.com/jbuffin/admiral/issues/1375) decided). The file won't do it.
- **Removing a rule doesn't revoke it** on a running thread or boat. It stays in force until that thread ends.
- Not checked: whether `thread/resume` of a thread that is still loaded in the same process reloads. From `thread_manager.rs` around line 2900, an already-loaded thread is returned as it is, so it shouldn't reload.
