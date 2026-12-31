# Can a harness stay here while its tools run on another machine?

Research for [#1780](https://github.com/jbuffin/admiral/issues/1780), 2026-12-31. Versions checked: Claude Code 2.1.358, Codex CLI 0.178.0 (source at tag `rust-v0.178.0`, commit `1009efd5`), Copilot CLI 1.0.129, Copilot SDK at commit `cee3a0ac`.

Marks:

- **documented**: the vendor's docs, or the CLI's own `--help`, say so.
- **source**: read in the vendor's public source or its README there, not in the product docs.
- **tested**: seen in the local test described at the end.
- **inferred**: follows from the above, not checked.
- **unconfirmed**: nothing settled it.

## Answer

| Harness | Can all its tools run elsewhere while the session stays here? | How | Stability |
| --- | --- | --- | --- |
| Codex CLI | **Yes, built in** (tested on one machine) | `codex exec-server` on the other machine, named in `environments.toml` or `CODEX_EXEC_SERVER_URL` here | Experimental; the setup is in the source, not the product docs |
| Claude Code | **No built-in way found.** Shell only, or substitute MCP tools | `CLAUDE_CODE_SHELL_PREFIX`, a rewriting hook, or MCP tools with the built-ins turned off | The parts are documented; using them for this is not |
| Copilot CLI | **No built-in way found.** Shell only, or substitute tools | `COPILOT_BASH_PATH`, a rewriting hook, MCP tools, or an SDK or extension tool that replaces a built-in | The parts are documented; extensions are experimental |

For test suites and builds alone, none of this is needed: any harness can run `ssh <box> 'make test'` as an ordinary shell command. The code still has to get there first, and Admiral's guard does not look inside the `ssh` (see below).

Whole-session remote modes (Claude Desktop's SSH sessions, Codex's `--remote` and the ChatGPT app's SSH hosts, Copilot cloud sessions) do not answer this question. They move the session along with the tools, which is direction A or B of [the map](https://github.com/jbuffin/admiral/issues/1778).

## Codex CLI

### `exec-server`: the split we asked about

`codex exec-server` is "a small JSON-RPC server for spawning and controlling subprocesses", with filesystem calls as well ([README][cx-readme], source). The Codex here is its client.

There are three ways to point Codex at one, all **source**:

- `$CODEX_HOME/environments.toml` ([`environment_toml.rs`][cx-toml]). Each `[[environments]]` entry has an `id` and either a `url` (`ws://` or `wss://`, with an optional `auth_bearer_token`) or a `program` with `args` that speaks the protocol over stdio. `default` picks one and `include_local = false` removes this machine. It applies to every session in that Codex home.
- `CODEX_EXEC_SERVER_URL` in the environment ([`environment_provider.rs`][cx-provider]). It makes the remote the only environment, for that process alone, and is read only when there is no `environments.toml`.
- The app-server's `environments` list on a thread or a turn ([app-server README][cx-appserver]).

A stdio entry could be SSH, with no port to open. This exact form is **inferred**; the test used a local program in the same place:

```toml
default = "box"
include_local = false

[[environments]]
id = "box"
program = "ssh"
args = ["box", "codex", "exec-server", "--listen", "stdio"]
```

| Part | Where it runs | Mark |
| --- | --- | --- |
| Model calls and login | Here | tested (no HTTP request went over the exec-server link) |
| Conversation file | Here, in `$CODEX_HOME/sessions` | tested |
| Hooks from the user's config | Here | tested |
| Shell commands | There | tested |
| File edits (`apply_patch`) | There, as `fs/readFile` and `fs/writeFile` | tested |
| Finding `AGENTS.md`, `.git` and `.agents/skills` | There | tested |
| Command sandbox | There, by the exec-server | source |

**Hooks.** `PreToolUse` fired here for the shell command and for the patch, before either ran, with the full command or patch text (tested). The payload also had `tool_target_is_remote: true`, which the [hooks page][cx-hooks] does not list. Codex's usual gaps remain: hosted tools such as web search fire no hook, and input typed into a running command does not fire it again (documented).

**What to know before building on it**

- **Status.** `codex --help` labels it `[EXPERIMENTAL]`. The product docs checked (app-server, configuration reference, CLI commands, hooks, remote connections) cover only `environment/info`, also marked experimental, and none mentions `environments.toml`. Related features (`deferred_executor`, `per_environment_context`, `multi_environment_mcp`, `subagent_thread_environments`) are "under development" and off in `codex features list`.
- **Paths.** The working directory is one absolute path used on both sides. `codex exec -C <dir>` fails if the directory is missing here, while the app-server's `thread/start` accepted one that does not exist here (both tested). Whether the TUI over `--remote`, which is how Admiral runs Codex, accepts one is **unconfirmed**.
- **A lost connection.** With the stdio program killed between two calls, the next patch failed, Codex told the model, and the session carried on. It did not restart the program for that call (tested). On a WebSocket, the server ends that client's processes when the connection closes; the README also describes resuming a session. How well that survives a real network drop is **unconfirmed**.
- **Security.** WebSocket auth is opt-in, and the README says to put remote access behind TLS or a protected transport. An open exec-server is remote code execution.
- **Versions.** The README says older executors may ignore newer fields, so keep both ends on one version.

### `--remote` is not this

`codex --remote ws://…` attaches the terminal UI here to an app-server there. The [docs][cx-app-docs] describe it as connecting "the Codex CLI terminal interface from another" machine. The app-server holds the agent, so the model calls, conversation file, hooks and tools are all there. Admiral already uses it on one machine, over a Unix socket. The ChatGPT desktop app's [SSH hosts][cx-remote-docs] also run commands and edit files on the host.

## Claude Code

No remote tool mode turned up in `--help`, the docs index, the environment variable reference, the tools reference or the hooks reference. [SSH sessions in Claude Desktop][cc-ssh] "run Claude Code on a remote machine", and hooks must be set up there by hand (documented). The installed binary holds undocumented strings about cloud sessions sending work to a "linked computer". That is the reverse direction and nothing to build on.

| Route | Shell | File tools | What Admiral's hook sees | Mark |
| --- | --- | --- | --- | --- |
| [`CLAUDE_CODE_SHELL_PREFIX`][cc-env] set to a wrapper that sends the command over SSH | There | **Here** | Every call, with the original command | Prefix documented and tested; SSH use inferred |
| `PreToolUse` hook that returns [`updatedInput`][cc-hooks] turning a command into `ssh …` | There | **Here** | Every call, with the original command | Documented; not tested |
| Built-ins off with [`--tools`][cc-cli], MCP tools for shell and files in their place | There | There | Every call, as `mcp__<server>__<tool>` | Documented; not tested as a set |

- **The first two routes split the machine in half.** `Bash` runs there while `Read`, `Edit` and `Write` stay here. In the test, `Bash` went through the prefix and `Write` did not. Both sides would need the same files, through a shared mount or constant syncing.
- **The prefix also wraps more than Bash.** It covers shell-form hooks, the status line and stdio MCP servers (documented; tested for hooks). A wrapper that sends everything over SSH would send Admiral's own hooks to the other machine too. Exec-form hooks skip it. It also receives Claude Code's whole shell line, which sources a snapshot file that exists only here (tested), so the wrapper has to deal with that.
- **MCP tools are the only full route.** The session, model calls, conversation file and hooks stay here. The cost is losing the built-in tools Claude is used to, along with anything keyed to their names: permission rules, Admiral's guard, and the edits shown in the UI (inferred).

## Copilot CLI

No remote tool mode turned up in `copilot --help`, its help topics or the [command reference][cp-ref]. [Cloud sandboxes][cp-cloud] run the "whole session" on GitHub's machines (documented). `--connect` joins a session that is already remote (documented).

| Route | Shell | File tools | What Admiral's hook sees | Mark |
| --- | --- | --- | --- | --- |
| `COPILOT_BASH_PATH` set to a wrapper that sends the command over SSH | There | **Here** | Every call | Variable in `copilot help environment`, and tested; SSH use inferred |
| `preToolUse` hook that returns [`modifiedArgs`][cp-hooks] | There | **Here** | Every call, with the original command | Documented; not tested |
| `--excluded-tools` for the built-ins, MCP tools in their place | There | There | Every call, under the MCP tool's name | Documented; not tested as a set |
| A [Copilot SDK][cp-sdk] tool with `overridesBuiltInTool: true` for `bash`, `edit` and so on | There | There | Unconfirmed | Documented for the SDK; not tested |

- `COPILOT_BASH_PATH` also runs command hooks (documented, tested), so it has the same trap as Claude Code's prefix. Copilot runs it once more as a login shell to read the environment.
- The SDK override keeps the built-in tool names, which makes it the cleanest substitute on paper. An [extension][cp-ext] can add tools to an ordinary CLI session, but extensions are experimental, and whether one may override a built-in is **unconfirmed**.
- The SDK's `sessionFs` is not a remote filesystem for the project. Its changelog describes it as redirecting "per-session storage (event log, large output files)".

## Admiral's hooks and guard

- **Status hooks keep working** on every route above, because the harness still fires them here. The exception is a shell wrapper that carries the hooks away with it.
- **The guard is Claude-only today.** Codex and Copilot ships have none ([hooks and guard](../agents/codebase/hooks-and-guard.md)), so remote tools take nothing away there.
- **The guard does not look inside `ssh`.** `admiral guard pretooluse` with autopilot on refused `gh pr merge 5` and allowed `ssh box 'gh pr merge 5'` (tested). It matters as soon as ships are told to send work over SSH. The GitHub branch rules remain the real gate.
- **The guard would not judge MCP shell tools.** Its matchers cover `Bash`, pull request reviews and tools with `merge` or `enqueue` in the name, so a call to `mcp__box__run` would never reach it (inferred from the matchers).
- **The guard reads script files from this machine.** For `bash deploy.sh` it opens the file here. If the command runs there, the guard may refuse for a missing file or read a different copy (inferred).

## What this means for the map

- Direction C in full, all tools elsewhere, is realistic for **Codex only**, and only as an experiment while `exec-server` is experimental.
- For Claude Code and Copilot, full direction C means writing and maintaining a set of remote tools. Direction A, the harness running there too, gets the same result with parts the vendors support.
- Direction C for heavy commands only works with all three today. The open problems are getting the working tree to the other machine and teaching the guard about `ssh`.
- Moving tools moves the load of builds, tests and searches. The harness process and its model traffic stay on this machine.

## Not confirmed

- Any of this between two real machines: latency, dropped links, or a Mac driving Linux.
- `exec-server` over SSH stdio, and Codex's TUI over `--remote` with a directory that exists only on the other machine.
- Whether Codex's own command sandbox behaves the same on the far side. The test ran with full access.
- Whether a Copilot extension can replace a built-in, and what `preToolUse` reports when an SDK tool does.
- How much worse each model works with substitute MCP tools.
- When OpenAI will call `exec-server` stable. No date was found.

## How the test was done

Each installed CLI ran one prompt with a throwaway config home and a fake model server on localhost, so nothing was billed and no real configuration changed. The fake model asked for one shell command and one file write. A `PreToolUse` hook logged what it received. The "other machine" was a second process on the same Mac, marked with an environment variable that the shell command printed. For Codex, the exec-server's incoming messages were logged as well. This shows which half does what, and says nothing about networks.

[cx-readme]: https://github.com/openai/codex/blob/1009efd55b938f3e7c7e04d2ca19e4e54b2d389d/codex-rs/exec-server/README.md
[cx-toml]: https://github.com/openai/codex/blob/1009efd55b938f3e7c7e04d2ca19e4e54b2d389d/codex-rs/exec-server/src/environment_toml.rs
[cx-provider]: https://github.com/openai/codex/blob/1009efd55b938f3e7c7e04d2ca19e4e54b2d389d/codex-rs/exec-server/src/environment_provider.rs
[cx-appserver]: https://github.com/openai/codex/blob/1009efd55b938f3e7c7e04d2ca19e4e54b2d389d/codex-rs/app-server/README.md
[cx-hooks]: https://learn.chatgpt.com/docs/hooks
[cx-app-docs]: https://learn.chatgpt.com/docs/app-server
[cx-remote-docs]: https://learn.chatgpt.com/docs/remote-connections
[cc-ssh]: https://code.claude.com/docs/en/desktop-ssh
[cc-env]: https://code.claude.com/docs/en/env-vars
[cc-hooks]: https://code.claude.com/docs/en/hooks
[cc-cli]: https://code.claude.com/docs/en/cli-reference
[cp-ref]: https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference
[cp-cloud]: https://docs.github.com/en/copilot/concepts/security-governance-and-network-settings/about-cloud-sandboxes
[cp-hooks]: https://docs.github.com/en/copilot/reference/hooks-reference
[cp-sdk]: https://github.com/github/copilot-sdk/blob/cee3a0ac6a3dea1947b399a40fe670c5e996211c/nodejs/README.md
[cp-ext]: https://docs.github.com/en/copilot/tutorials/create-an-extension
