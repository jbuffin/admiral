# What Admiral can see and answer of a vendor cloud session

Research for [Research: what can Admiral see and answer of a vendor cloud session?](https://github.com/jbuffin/admiral/issues/1493), part of the map [ships run on remote compute](https://github.com/jbuffin/admiral/issues/1488). The starting point was the "Copilot cloud agent", "Claude Code on the web" and "Codex cloud" rows of [the options findings](https://github.com/jbuffin/admiral/blob/research/cloud-ships-scouts/docs/research/cloud-ships-options.md).

Researched 2026-12-16, read-only: no cloud task was started and nothing was created on any service. Sources are the vendors' own docs and source code, linked inline. CLI versions on this Mac: `gh` 2.107.0, Claude Code 2.1.351, `codex-cli` 0.178.0, GitHub Copilot CLI 1.0.128. "Help shows" means the flag appears in that CLI's local `--help`.

The engineer's plans: GitHub Pro, a Claude subscription, a ChatGPT plan.

## Bottom line

All three now have a terminal client that can start a cloud session and send it a message. They differ in whether a program can follow the session and answer a stop.

- **Copilot is the most open, and it changed since the scouts looked.**
  - Since 2026-10-28 a Copilot session runs by default in a **cloud sandbox**, not an Actions job. The 59-minute cap applies only to Actions-based sessions.
  - Two ways in:
    - The **agent tasks REST API** and `gh agent-task` (both preview). They start a task, give a state list that includes `waiting_for_user`, and link the PR. They can't send a follow-up or answer a stop.
    - The **Copilot SDK** with its `cloud` option, which has Go bindings. It starts a cloud session, streams its events, and answers permission requests through a callback. That makes it the closest thing to a real ship.
  - Billing: AI credits for the model, plus sandbox compute drawn from the GitHub plan's included compute ($18 a month on GitHub Pro), metered since 2026-11-23.
  - All of this needs a paid Copilot plan. GitHub Pro alone doesn't include Copilot in the cloud.
- **Claude Code on the web can be started and sent to, but not followed.**
  - Start with `claude --cloud "task"`. Send with `claude -p "msg" --cloud <id>` (JSON result available). `claude --teleport <id>` pulls the session into a local terminal.
  - There is no documented way to list sessions, read their state or stream events.
  - The repo's `.claude/settings.json` hooks do run in the cloud. That's a possible route for the session to report out, but unproven.
  - Included in the Claude plan with no VM charge. The VM pauses after a few minutes idle and is reclaimed later. The docs give no hard expiry time.
- **Codex cloud has real CLI support, but none of it is in the public docs yet.**
  - `codex --cloud`, `codex resume --cloud` and `codex exec --cloud` shipped in openai/codex between 2026-12-01 and 2026-12-03. Help shows them in 0.178.0.
  - `codex exec --cloud` exits with an error when the thread needs approval or input. The repo's native cloud client says approval replies are "subsequent slices".
  - The public CLI reference only mentions an experimental `features.tui_multi_backend` Local/Cloud switch.
  - Included in Plus with a 2 vCPU / 8 GiB VM. Saved VM state is recoverable for 7 days.

So a "hosted ship" is buildable today for Copilot (through the SDK) and only half-buildable for Claude (start and send, then poll the PR). For Codex it can only be prototyped against undocumented flags.

## Copilot cloud agent (Copilot in the cloud)

| | Finding | Source |
| --- | --- | --- |
| **Start** | **REST:** `POST /agents/repos/{owner}/{repo}/tasks` with `prompt`. Also optional `model`, `custom_agent`, `create_pull_request` (default false), `base_ref`, and `head_ref` (commit to an existing PR's branch). Needs header `X-GitHub-Api-Version: 2026-03-10` and a user token (PAT, OAuth, or App user-to-server); installation tokens are refused. | [REST reference](https://docs.github.com/en/rest/agent-tasks/agent-tasks), [via the API](https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/use-cloud-agent-via-the-api) |
| | **CLI:** `gh agent-task create "…" [--base B] [--custom-agent A] [-F file] [--follow]`. | [gh agent-task create](https://cli.github.com/manual/gh_agent-task_create) |
| | **SDK:** `createSession({ cloud: { repository: { owner, name, branch } }, onPermissionRequest })`. Go has `CloudSessionOptions` / `CloudSessionRepository` in `github.com/microsoft/copilot-sdk/go/v2` (v2.0.15). The first `send` must wait for `session.start` with `producer == "copilot-agent"`, or the prompt is silently dropped. | [Cloud sessions (SDK)](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/cloud-sessions), [`go/types.go`](https://github.com/github/copilot-sdk/blob/main/go/types.go) |
| | **Interactive:** `copilot --cloud`, interactive only (no `-p` or `-i`). This flag is **not** in the local `copilot --help` for 1.0.128. Also `/delegate` or `&` inside a local CLI session. | [About cloud sandboxes](https://docs.github.com/en/copilot/concepts/security-governance-and-network-settings/about-cloud-sandboxes), [Delegating tasks](https://docs.github.com/en/copilot/how-tos/copilot-cli/use-copilot-cli/delegate-tasks-to-cca) |
| **Follow** | **REST:** task and session `state` is one of `queued`, `in_progress`, `completed`, `failed`, `idle`, `waiting_for_user`, `timed_out`, `cancelled`. `GET /agents/tasks/{id}` returns `sessions[]`, each with `state`, `head_ref`, `model`, `usage` (`ai_credits` amount) and `error.message`. The task's `artifacts` give the PR (`type: pull`, `data.id`) or branch. **No log endpoint.** Poll only. | [REST reference](https://docs.github.com/en/rest/agent-tasks/agent-tasks) |
| | **CLI:** `gh agent-task view <id or PR> --log --follow`, plus `--json`. | [gh agent-task view](https://cli.github.com/manual/gh_agent-task_view) |
| | **SDK:** a live event stream: `session.start`, `session.info` (`infoType: "remote"` gives `https://github.com/copilot/tasks/{sessionId}`), `assistant.message_delta`, `assistant.message`. Those are the only events documented for cloud. | [Cloud sessions (SDK)](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/cloud-sessions) |
| **Answer a stop** | **SDK:** a permission request goes to `onPermissionRequest` (example returns `approve-once`). The Go SDK also has `UserInputHandler` and `RPC.UI.HandlePendingUserInput`, but the cloud page documents only permissions, so **whether questions reach an SDK client in a cloud session is unconfirmed.** Resume with `resumeSession(id, { onPermissionRequest })`, without `cloud`. | Same |
| | **Web, Mobile and CLI:** a cloud session can be steered from github.com/copilot, GitHub Mobile, or Copilot CLI (`/resume`, the Sessions tab, or `--connect[=ID]`). Each steering message costs AI credits and lands after the current tool call. Tool permission modes are Assisted (default), Always ask, and Allow all. | [Managing agent sessions](https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/track-copilot-sessions), [Copilot in the cloud on GitHub](https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/make-changes-to-an-existing-pr), [CLI reference](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference) |
| | **PR comments:** `@copilot` in a PR comment starts a new session on that PR, which remembers earlier sessions. Comments on the *issue* after assignment are ignored. Only commenters with write access count. | [Copilot in the cloud on GitHub](https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/make-changes-to-an-existing-pr) |
| | **REST:** no follow-up, cancel or answer endpoint. | [REST reference](https://docs.github.com/en/rest/agent-tasks/agent-tasks) |
| **PR** | Copilot opens a draft PR and requests your review (`/delegate`), or opens one when `create_pull_request: true`. Commits are authored by Copilot with you as co-author, are signed, and link to the session log. | [Delegating tasks](https://docs.github.com/en/copilot/how-tos/copilot-cli/use-copilot-cli/delegate-tasks-to-cca), [Managing agent sessions](https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/track-copilot-sessions) |
| **Limits** | **Actions-based sessions:** 59 minutes, "cannot be extended or bypassed". These are the sessions that use `copilot-setup-steps.yml`, self-hosted or larger runners, or Windows. | [About cloud agent](https://docs.github.com/en/copilot/concepts/agents/coding-agent/about-coding-agent) |
| | **Cloud sandbox sessions:** "no one-hour cap on total running session time". A stopped session keeps a snapshot and resumes later. No other cap is documented. The allowlist firewall applies, and allowlist changes reach only new sessions. A sandbox can join the engineer's tailnet. | [Connected Copilot cloud changelog](https://github.blog/changelog/2026-10-28-work-from-anywhere-with-a-new-connected-copilot-cloud-experience/), [About cloud sandboxes](https://docs.github.com/en/copilot/concepts/security-governance-and-network-settings/about-cloud-sandboxes) |
| **Billing on the engineer's plan** | **Model use:** Copilot cloud agent draws on AI credits. Copilot Pro is $10 a month for 1,500 credits, and a long session on a frontier model costs more. | [Billing for individuals](https://docs.github.com/en/copilot/concepts/billing-and-usage/individuals/billing) |
| | **Compute:** sandbox compute and memory draw on the account plan's included compute, the same pool as Actions minutes. **GitHub Pro includes $18 a month.** Rates are $0.000024 per vCPU-second and $0.000003 per GiB-second; snapshot storage is $0.005 per GiB-month. A 2 vCPU / 4 GiB sandbox (the docs' example size) costs about $0.22 an hour, so roughly 80 hours a month if nothing else uses the pool. Billing started 2026-11-23. An AI-credits budget does not cap it; a separate sandbox budget does. | [Billing for cloud sandboxes](https://docs.github.com/en/billing/concepts/product-billing/cloud-and-local-sandboxes), [Product usage included](https://docs.github.com/en/billing/reference/product-usage-included) |
| | **Plan required:** Copilot in the cloud needs a paid Copilot plan (Student, Pro, Pro+ or Max). The plans page contradicts itself about Copilot Free. A GitHub Pro account without a Copilot plan doesn't qualify. | [Plans](https://docs.github.com/en/copilot/get-started/plans), [changelog](https://github.blog/changelog/2026-10-28-work-from-anywhere-with-a-new-connected-copilot-cloud-experience/) |
| **Documented and stable?** | **Documented, all preview.** The REST API is "public preview and subject to change". `gh agent-task` is "in preview and subject to change without notice". | [REST reference](https://docs.github.com/en/rest/agent-tasks/agent-tasks), [gh agent-task](https://cli.github.com/manual/gh_agent-task) |
| | **Conflict:** the REST reference says "start a task" needs Copilot Business or Enterprise, while the 2026-06-04 changelog says Pro, Pro+ and Max can use it. | [changelog](https://github.blog/changelog/2026-06-04-agent-tasks-rest-api-now-available-for-copilot-pro-pro-and-max) |
| | The SDK cloud page has no preview banner. The SDK repo is moving to the Microsoft org. Custom environments (`copilot --host-environment`) are public preview. | [copilot-sdk README](https://github.com/github/copilot-sdk) |

**Also relevant:** Copilot can run a session on a **custom environment**: a Linux machine or codespace running `copilotd`, registered with `copilot --host-environment NAME`. It is single-user, in public preview, and works with all Copilot plans. That is a vendor-made version of the remote-host idea, with GitHub's clients as the dashboard instead of Admiral. ([Creating a custom environment](https://docs.github.com/en/copilot/how-tos/copilot-on-github/customize-copilot/customize-cloud-agent/create-a-custom-environment))

## Claude Code on the web (cloud sessions)

| | Finding | Source |
| --- | --- | --- |
| **Start** | `claude --cloud "task"` creates a new cloud session for the current repo, cloning the GitHub remote at the current branch, so push first. One repository per `--cloud`. Without the Claude GitHub App it may upload a bundle of the local repo. Needs a claude.ai sign-in, not an API key or a third-party provider. Help shows `--cloud` and `--environment <id>`. | [Use Claude Code in the cloud](https://code.claude.com/docs/en/claude-code-on-the-web) |
| | **Scheduled-task API trigger:** `POST https://api.anthropic.com/v1/claude_code/routines/{trig_id}/fire` with a per-task bearer token and `anthropic-beta: experimental-cc-routine-2026-04-01`. It returns `claude_code_session_id` and `claude_code_session_url`. A fixed prompt plus `text`, with hourly run limits. | [Scheduled tasks](https://code.claude.com/docs/en/routines) |
| **Follow** | **No documented list, state or event API.** You follow a session on claude.ai/code or the mobile app. | [Use Claude Code in the cloud](https://code.claude.com/docs/en/claude-code-on-the-web) |
| | `claude --teleport` (picker) lists cloud sessions interactively. `--resume` doesn't list them. | Same |
| | From a local session connected to Remote Control, Claude's own cross-session messaging can list cloud sessions, but that's a model tool, not an API. | [Cross-session messaging](https://code.claude.com/docs/en/cross-session-messaging) |
| | Agent view (`claude agents`) shows "needs input" only for local background sessions. | [Agent view](https://code.claude.com/docs/en/agent-view) |
| | **Hooks:** the repo's `.claude/settings.json` hooks, plus `deny` and `ask` rules, *do* run in a single-repo cloud session. User-level hooks don't. A repo hook could post state out (for example to a tailnet address), but that's untested and depends on the network level. | [Cloud environments](https://code.claude.com/docs/en/cloud-environments) |
| **Answer a stop** | `claude -p "msg" --cloud <session-id or URL>` queues one message and exits. `--output-format json` gives `{ok, session_id, url}`. It can run from any signed-in machine. Questions can be answered "up to environment expiry". | [Use Claude Code in the cloud](https://code.claude.com/docs/en/claude-code-on-the-web) |
| | **Whether a queued message answers a *permission* prompt, as opposed to a question or the next turn, is not documented.** Permission mode is chosen from the session's mode dropdown. | Same |
| | `claude --teleport <id>` pulls the session into a local terminal as a **copy**. Later local work doesn't go back to the cloud session. It needs a clean git state, the same repo, and the branch pushed. | Same |
| **PR** | Created from claude.ai/code when the session completes, or after teleporting. **Auto-fix** watches the PR for CI failures and review comments (`/autofix-pr` from the terminal). It needs the Claude GitHub App on the repo. | Same |
| **Limits** | **Idle:** the VM pauses after "a few minutes without activity". A paused VM "can later be reclaimed". Reopening reprovisions it with the conversation restored but running shell commands lost. **No hours are given.** | [Cloud environments](https://code.claude.com/docs/en/cloud-environments), [Environment expired](https://code.claude.com/docs/en/claude-code-on-the-web) |
| | **Size and timeouts:** about 4 vCPU, 16 GB RAM, 30 GB disk. Bash default timeout is 2 minutes (up to 10). The setup-script cache lasts about 2 days. | [Cloud environments](https://code.claude.com/docs/en/cloud-environments) |
| | **Rate limits:** shared with all of the account's Claude usage. | [Use Claude Code in the cloud](https://code.claude.com/docs/en/claude-code-on-the-web) |
| **Billing on the engineer's plan** | Pro, Max, Ultra or Team. "counts toward your plan's usage limits … no separate charge for the cloud VM." | Same |
| **Documented and stable?** | `--cloud`, `-p --cloud <id>` and `--teleport` are documented with no preview label. | Same |
| | Scheduled tasks and their `/fire` endpoint are **research preview** behind a dated beta header. | [Scheduled tasks](https://code.claude.com/docs/en/routines) |
| | Self-hosted environments (sessions on your own runner) are **public beta, Team and Enterprise only**, so they're not on the engineer's plan. | [Self-hosted environments](https://code.claude.com/docs/en/self-hosted-environments) |

## Codex cloud

| | Finding | Source |
| --- | --- | --- |
| **Start** | `codex --cloud [--env ENV_ID]` (interactive), `codex agents --cloud`, and `codex exec --cloud "prompt"` (scripted, `--json` for JSONL events). Without `--env`, Codex infers the project from the GitHub origin. `--cloud` refuses local sandbox, approval, profile and worktree flags. Help shows `--cloud` and `--env` on `codex exec` in 0.178.0. | [`cloud_options.rs`](https://github.com/openai/codex/blob/main/codex-rs/utils/cli/src/cloud_options.rs), [openai/codex#65063](https://github.com/openai/codex/pull/65063), [openai/codex#65586](https://github.com/openai/codex/pull/65586) |
| | On the web, desktop or mobile: Work in > Cloud. | [Codex Cloud](https://learn.chatgpt.com/docs/cloud) |
| **Follow** | `codex exec --cloud --json` streams JSONL for the turn it started. | openai/codex#65586 |
| | `codex resume --cloud <id or name>` reattaches interactively. The TUI's Command Center lists and preloads cloud threads (December 2026 PRs). | openai/codex#65063 |
| | The repo's `codex-cloud-client` crate talks to a native ThreadService gRPC (`Resume`, `Attach`, `ListTurns`, `ListItems`). Its README says "No production URL is assumed" and public ingress is "a rollout assumption". It is internal, not an API. | [cloud-client README](https://github.com/openai/codex/blob/main/codex-rs/cloud-client/README.md) |
| **Answer a stop** | `codex exec --cloud` **exits with an error** when the thread needs approval or user input. | openai/codex#65586 |
| | `codex exec resume --cloud <UUID> "msg"` sends the next turn. | Same |
| | The native client handles `Steer` and `Queue` input, but "Approval replies and reconnect are subsequent slices". | [cloud-client README](https://github.com/openai/codex/blob/main/codex-rs/cloud-client/README.md) |
| | The docs say to answer approval prompts in the conversation (web, app, or Slack). | [Cloud environments](https://learn.chatgpt.com/docs/environments/cloud-environments) |
| | **Whether the interactive `codex --cloud` TUI answers approvals is not confirmed.** | |
| **PR** | Review in the conversation, then "commit or open a pull request when you're ready". `@codex` on GitHub PRs belongs to **Codex Cloud (Legacy)**, which OpenAI plans to deprecate. | [Codex Cloud](https://learn.chatgpt.com/docs/cloud), [Cloud environments](https://learn.chatgpt.com/docs/environments/cloud-environments) |
| **Limits** | Plus: 2 vCPU, 8 GiB, 8 GiB disk (Pro: 4 / 16 / 32). Saved VM state is "recoverable for up to seven days after you last start a turn or resume the task". No per-task time cap is documented. | [Cloud environments](https://learn.chatgpt.com/docs/environments/cloud-environments) |
| **Billing on the engineer's plan** | Included in Plus and Pro, sharing the plan's Codex allowance. "Cloud tasks may use more of your allowance than local messages." Credits continue past the limit. | [Pricing](https://learn.chatgpt.com/docs/pricing) |
| **Documented and stable?** | **The CLI cloud flags are undocumented.** The public CLI reference doesn't mention `--cloud`. It describes only an "experimental Cloud connection" behind `features.tui_multi_backend`. | [CLI reference](https://developers.openai.com/codex/cli/reference) |
| | The code is a week or two old and changing daily (more than 25 cloud PRs merged 2026-12-01 to 12-16). | [openai/codex PRs](https://github.com/openai/codex/pulls?q=is%3Apr+is%3Amerged+cloud+in%3Atitle) |
| | No `codex cloud` subcommand exists on main. | |

## What this means for a hosted ship

| | Copilot | Claude Code | Codex |
| --- | --- | --- | --- |
| Admiral starts it | Yes (SDK, REST, `gh`) | Yes (`claude --cloud`) | Yes, undocumented (`codex exec --cloud`) |
| Admiral sees "needs you" | Yes: REST `waiting_for_user`, or an SDK permission callback | No (unless a repo hook reports out, untested) | No: `exec` exits on it |
| Admiral answers a permission prompt | Yes, through the SDK | Not documented | No |
| Admiral sends a follow-up | SDK, CLI, or `@copilot` on the PR | `claude -p --cloud <id>` | `codex exec resume --cloud <id>` |
| Back to a local ship | `copilot --connect` / `/resume` (same session, live) | `claude --teleport` (a copy) | `codex resume --cloud` (still cloud) |
| PR to moor on | Native, in REST `artifacts` | Made from the web or after teleport | Made from the conversation |
| Cost on these plans | AI credits plus included compute ($18 a month pool) | Plan usage only | Plan usage only |

## Open questions this raised

- Does the Copilot SDK's user-input handler fire for a **cloud** session, so Admiral can answer a question as well as a permission? (Testable with one SDK session; costs a few credits and some compute.)
- Does a `claude -p --cloud <id>` message clear a pending **permission** prompt, or only answer a question?
- Can a repo-level hook in a Claude cloud session reach Admiral (over the tailnet, or a public relay) to report state the way local hooks do? Would that be acceptable as a privacy matter?
- Which Copilot cloud-sandbox size does a session get, and is there an idle stop? Both decide the real hours per month inside the $18 pool.
- Do `gh agent-task` and the REST API see cloud-sandbox sessions started from the CLI or SDK, or only cloud-agent tasks?
- Does the engineer have a paid Copilot plan, and does the REST start work on it (Business-only per the reference, Pro and up per the changelog)?
- Copilot's custom environment (`copilotd` on a Linux box) overlaps with the remote-host idea. Should Admiral be one of its clients, or ignore it?
