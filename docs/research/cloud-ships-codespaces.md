# Could Admiral launch ships in GitHub Codespaces?

This is read-only research. I made no codespaces, issues or code changes. GitHub facts were checked against docs.github.com on 2026-12-16 and are cited inline. Facts about Admiral cite files in this repository.

## Verdict

**Fold it into paired stations, and don't build it now.** Codespaces is cheap enough on Pro and has everything needed to drive it (`gh codespace`, a REST API, user secrets, devcontainers). But three things make it a poor fit for how Admiral runs ships today:

- **A codespace stops after 12 hours, however busy it is.**
- **Every part of following a ship reads the local disk or a local socket.**
- **ADR 0059 keeps a ship on its station for life**, while a codespace is short-lived.

The workable shape is "a codespace runs Admiral and is a station". That needs a Linux build and a station that can come and go, and both are worth having for other reasons. Revisit Codespaces once those exist. Until then, one cheap manual experiment (below) settles the open questions about logins and idling.

## 1. What Codespaces offers

| Topic | Fact | Source |
|---|---|---|
| Pro quota | **180 core-hours and 20 GB-month a month** (Free: 120 and 15). Core-hours are hours × cores, so Pro covers 90 h on 2 cores or 45 h on 4 cores. | [billing: Codespaces](https://docs.github.com/en/billing/concepts/product-billing/github-codespaces), [plans](https://docs.github.com/en/get-started/learning-about-github/githubs-plans) |
| Pro price | Not confirmed. The pricing page I could reach lists no Pro entry, so the $4/month figure is the engineer's, not GitHub's. Pro's new "$18 included compute" covers Actions and Copilot cloud sandboxes, not Codespaces core-hours. | [plans](https://docs.github.com/en/get-started/learning-about-github/githubs-plans), [sandboxes billing](https://docs.github.com/en/billing/concepts/product-billing/cloud-and-local-sandboxes) |
| Price beyond the quota | 2-core $0.18/h, 4-core $0.36/h, 8-core $0.72/h, 16-core $1.44/h, 32-core $2.88/h; storage $0.07 per GB-month, measured hourly. Storage counts **what is used**: on the default image that is only the repo and files added, not the image. | [billing](https://docs.github.com/en/billing/concepts/product-billing/github-codespaces) |
| Spending cap | With no payment method, use stops at the quota. With one, **budgets** (which replaced "spending limits") can stop usage. I could not confirm that a personal account defaults to a $0 budget. GitHub has sent 90% and 100% usage emails since March 2026. | [budgets](https://docs.github.com/en/billing/how-tos/set-up-budgets), [changelog](https://github.blog/changelog/2026-03-03-email-notifications-for-included-usage-thresholds/) |
| Machines | From 2 cores, 8 GB RAM and 32 GB disk up to 32 cores, 128 GB and 128 GB. A 4-core machine has 16 GB RAM and 64 GB disk. | [what are codespaces](https://docs.github.com/en/codespaces/about-codespaces/what-are-codespaces), [REST machines](https://docs.github.com/en/rest/codespaces/machines) |
| Idle timeout | Defaults to 30 min; settable from 5 to **240 min** in settings or per codespace (`--idle-timeout`). **Terminal input or output resets it.** A silent wait, such as a harness sitting at a question, times out. | [timeout](https://docs.github.com/en/codespaces/setting-your-user-preferences/setting-your-timeout-period-for-github-codespaces) |
| **Maximum lifetime** | "A codespace has a maximum lifetime of 12 hours, regardless of your idle timeout policy or settings. This limit applies even while you are actively using the codespace." Stopping kills its processes, and a rebuild loses anything outside `/workspaces`. | [lifecycle](https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle) |
| Retention | A stopped codespace is deleted after 0–30 days (default 30), unpushed work included. Set it per codespace with `--retention-period`. | [auto-delete](https://docs.github.com/en/codespaces/setting-your-user-preferences/configuring-automatic-deletion-of-your-codespaces) |
| Prebuilds | An Actions workflow builds the image ahead of time per repo, branch and config, stopping before `postCreateCommand`. Costs Actions minutes plus storage. Works for personal repos. | [prebuilds](https://docs.github.com/en/codespaces/prebuilding-your-codespaces/about-github-codespaces-prebuilds) |
| Devcontainer | Features (for example `ghcr.io/devcontainers/features/sshd:1`, which `gh codespace ssh` needs on custom images), `postCreateCommand`, recommended `secrets`, and `customizations.codespaces.repositories` to widen the token to other repos. | [recommended secrets](https://docs.github.com/en/codespaces/setting-up-your-project-for-codespaces/configuring-dev-containers/specifying-recommended-secrets-for-a-repository), [repo access](https://docs.github.com/en/codespaces/managing-your-codespaces/managing-repository-access-for-your-codespaces) |
| Secrets | User secrets: up to 100, 48 KB each, chosen per repo, exported as environment variables. A new secret reaches only new or restarted codespaces. | [user secrets](https://docs.github.com/en/codespaces/managing-your-codespaces/managing-your-account-specific-secrets-for-github-codespaces) |
| The codespace's token | `GITHUB_TOKEN` is scoped to the source repo (read/write with write access), reissued at each start, and expires after about a working day. It can push and open PRs on that repo. | [security](https://docs.github.com/en/codespaces/reference/security-in-github-codespaces) |
| CLI | `gh codespace create -R -b -m --idle-timeout --retention-period --devcontainer-path -d --default-permissions`, `ssh [-c] [cmd] [--config]`, `ports forward/visibility`, `cp`, `list --json`, `logs`, `stop`, `delete`. | [gh codespace](https://cli.github.com/manual/gh_codespace), [create](https://cli.github.com/manual/gh_codespace_create), [ssh](https://cli.github.com/manual/gh_codespace_ssh) |
| REST API | `POST /user/codespaces` (with `idle_timeout_minutes`, `retention_period_minutes`, `machine`, `devcontainer_path`), `GET`, `start`, `stop`, `DELETE`, `exports`. Classic tokens need the `codespace` scope. | [REST codespaces](https://docs.github.com/en/rest/codespaces/codespaces) |
| Concurrency | GitHub says there are caps on total and running codespaces but publishes no numbers for personal accounts. **Open question.** | [lifecycle](https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle) |

**A competing option worth knowing about.** Copilot CLI's `--cloud` sandboxes are a separate product, billed from Pro's $18 compute pool ([sandboxes billing](https://docs.github.com/en/billing/concepts/product-billing/cloud-and-local-sandboxes)). They run only Copilot, but they are GitHub's own answer to "run the agent remotely".

## 2. How Admiral runs a ship today, and what is local-only

Everything assumes **one machine and one filesystem**. There is no SSH transport or remote-host abstraction anywhere in `internal/`.

- **Launch.** `internal/launcher/launcher.go` `Launch` makes a worktree under `$ADMIRAL_HOME/worktrees/<session>` (or clones with the station's `gh`). `shipEnv` puts `$ADMIRAL_HOME/bin`, a link to the running binary, first on PATH, and `shipContract` sets `ADMIRAL_REPORT`, `ADMIRAL_FINDINGS`, `ADMIRAL_INBOX`, `ADMIRAL_CREW_DIR` and the rest as **local paths** (launcher.go ~1241–1280). Restricted temp dirs and sandbox profiles are macOS-specific (`restricted_temp.go`).
- **tmux.** There is one tmux server per fleet with a unix socket under `$ADMIRAL_HOME`. Admiral follows panes in **control mode**, answers with `send-keys` and `paste-buffer`, reads with `capture-pane`, and attaches the terminal with `tmux attach` (`internal/sessionhost/server.go`, `tmux_ops.go`). All of it execs the local `tmux` binary.
- **Following a ship.** Hooks never call the server. `admiral hook` writes `@admiral-state` pane options on the local socket (ADR 0007, `internal/cli/hook.go`). The conversation comes from **local transcript files** in the config home (`internal/transcriptfs`, `internal/shipconv`), with paths checked against the local config dir. Usage and outcomes are read from the same local stores.
- **Answering stops.** Claude answers go by keys through `send-keys` (ADR 0029). **Copilot** answers go through `--ui-server` on localhost, after an `lsof` port-owner check (ADR 0072, `shipconv/uiserver.go`). **Codex** answers go over the app-server **unix socket**, after a peer-PID descendant check (ADR 0073, `codexpane.go`, `codexlive.go`). Those owner checks only make sense on the same machine.
- **The autopilot guard.** `admiral guard pretooluse` parses the command and needs only the `admiral` binary and `ADMIRAL_AUTOPILOT=1`, with no server. It would run fine remotely, but it writes `guard_denied` lines to its own disk.
- **Reports and findings** are files under `$ADMIRAL_HOME/reports/` that the server reads from disk (`ships/outcomes.go`, `ships/moor.go`). `admiral message` and `admiral lock` are HTTP to `127.0.0.1:$ADMIRAL_PORT`, and `lock` refuses non-local callers.
- **PRs.** The ship pushes and opens its own PR with whatever `gh` and git credentials its environment has. Admiral injects no token. In a codespace the built-in `GITHUB_TOKEN` would do this for the codespace's own repo.
- **Harness logins.** Claude and Copilot logins sit in the **macOS Keychain**. Codex uses `auth.json` in `CODEX_HOME`. Nothing handles `claude setup-token` or `CLAUDE_CODE_OAUTH_TOKEN` (`setup-token` appears only in the refused list, `hookargs.go`). None of this carries into a Linux codespace.
- **Platforms.** Releases are `darwin/arm64` only (Makefile ~102), with Windows by hand (ADR 0064). Linux compiles (CI `ubuntu` runs `make check`, and there are `!windows`/`!darwin` files), but nothing ships a Linux build. Codespaces are Linux.

## 3. The three hard parts

### (a) Harness login inside the codespace: workable

All three logins can come in through Codespaces user secrets, which arrive as environment variables:

- **Claude Code:** a `CLAUDE_CODE_OAUTH_TOKEN` secret holding the long-lived token from `claude setup-token` (subscription login), or `ANTHROPIC_API_KEY`. I took this from what I know of Claude Code, not from a doc fetched here; verify it. Admiral would need to stop refusing or ignoring that path for these docks only.
- **Copilot CLI:** it reads `COPILOT_GITHUB_TOKEN`, then `GH_TOKEN`, then `GITHUB_TOKEN`, and needs a fine-grained PAT with "Copilot Requests". **Gotcha:** the codespace's own `GITHUB_TOKEN` would be picked up and fail, so set a `COPILOT_GITHUB_TOKEN` secret ([install](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli), [auth troubleshooting](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/troubleshoot-copilot-cli-auth)).
- **Codex:** an `OPENAI_API_KEY` secret works for API billing. A ChatGPT-plan login needs device auth or a copied `auth.json`, which is awkward for a fresh codespace each time. Codex's one-time hook trust per `CODEX_HOME` (ADR 0007) would also come back with every new codespace. I did not verify the Codex details against OpenAI docs.

The risk is spread, not difficulty: one long-lived subscription token per harness sits in GitHub's secret store, exported to every codespace of the selected repos.

### (b) Controlling a remote ship over SSH: the expensive part

`gh codespace ssh -c NAME -- <cmd>` and `--config` (plain `ssh`, `scp`, `rsync`) give the transport. But it touches nearly everything in section 2:

- control mode over SSH means one long-lived connection per fleet tmux server;
- transcripts, usage, reports and findings are files that would need pulling back or a remote reader;
- the Copilot port and the Codex socket need forwarding, and their owner checks would have to run on the remote side;
- `admiral message` and `admiral lock` would need a reverse tunnel.

That amounts to writing a second session host. The far cheaper version is **Admiral itself running inside the codespace as a station**. Everything stays local to that box, and the existing relay (`internal/relay`, `docs/agents/codebase/stations.md`) does the remote part.

### (c) Idle timeout and cost on long voyages: partly workable, one hard wall

- **Idle:** set `--idle-timeout 240m`. Terminal output resets the timer, so a working harness keeps the codespace alive. A ship waiting on Needs you goes silent and stops after at most 4 h. Admiral would have to treat "stopped" as resumable rather than lost.
- **The 12-hour lifetime is a hard wall**, and nothing extends it. An overnight voyage or a moored ship waiting days for review cannot live in one codespace. Admiral would have to restart the codespace (processes die, `/workspaces` survives) and resume the harness conversation from disk. That is the "Recover ships after a crash" path made routine.
- **Cost:** set `--retention-period` short, stop the codespace the moment its PR is out, and delete it once the ship sails off. Every codespace left to idle out wastes up to the timeout in compute.

## 4. Relation to paired stations (#1110)

The station spec is the right home, but it assumes a station is a long-lived Mac. Specifically:

- **ADR 0053 / Station** in `GLOSSARY.md`: "a Mac or a Windows PC". A codespace would add Linux.
- **ADR 0054**: a station token is bound to the Tailscale login **and the tailnet node** that paired it, and tagged nodes are refused. Tailscale runs in a codespace (there is a devcontainer feature), but each new codespace is a new node, so it would need pairing each time. An ephemeral node is usually tagged, and tagged nodes are refused.
- **ADR 0059**: a ship stays on its station for life, and an offline station's ships are "offline, never lost". A codespace that stops at 12 h and is deleted after a week contradicts "for life" unless the codespace-station is kept per fleet or repo rather than per ship.
- **ADR 0057**: the chosen station runs the whole launch from its own fleet and config, which fits a long-lived "cloud station" codespace with its own fleet.

So "a codespace is one kind of station" works only as **one long-lived codespace per repo acting as a cloud station**, restarted when it hits 12 h. It cannot be one codespace per ship. That needs:

1. a Linux build of Admiral;
2. an Admiral that comes back after a stop and resumes its ships (it already handles a crash; it would need to treat this as routine);
3. token-based harness logins;
4. a pairing rule that tolerates a node that is re-created.

It also inherits the fact that one codespace is scoped to **one repo** by default (`customizations.codespaces.repositories` widens that), whereas a station today serves many docks.

## 5. Monthly cost for a moderate user

Assume 3 ships a day of about 1 h each, plus about 15% overhead for create, setup and the tail before Admiral stops the codespace. Storage stays well inside 20 GB-month if each codespace is deleted when its ship sails off.

| Pattern | 2-core | 4-core |
|---|---|---|
| 30 days a month (90 h, ~104 h with overhead) | ~207 core-h, so ~27 over the quota × $0.09 ≈ **$2.40/mo** | ~414 core-h, so ~234 over × $0.09 ≈ **$21/mo** |
| Weekdays only (22 days, ~76 h) | ~152 core-h, **inside the quota: $0** | ~304 core-h, so ~124 over ≈ **$11/mo** |

($0.18/h on 2 cores is $0.09 per core-hour, the same rate at every size.) Pro's quota just covers a 2-core habit, and 4-core costs roughly a coffee a week. Cost is not the blocker. A forgotten 4-core codespace idling 4 h a day costs about $3.60/week extra.

## What's useful

- Burst capacity off the Mac and off its battery, and real Linux.
- A clean, throwaway environment per repo from a devcontainer, with no worktree clutter.
- PRs from the codespace's own scoped `GITHUB_TOKEN`.
- Everything is scriptable: `gh codespace create/ssh/stop/delete`, the REST API and `list --json`.
- On iPad, a codespace's ship keeps going with the Mac asleep, if the codespace runs Admiral as a station.

## What blocks it

1. **The 12-hour lifetime and the stop on silent waits** clash with moored ships and Needs you waits, and with ADR 0059.
2. **Ship control is local-only** (tmux socket, transcript files, Copilot and Codex owner checks, reports, `lock`). SSH-driving a bare harness means a second session host.
3. **No Linux release**, Keychain-based logins, and macOS-only restricted temp dirs.
4. **Station pairing is bound to a stable, untagged tailnet node.**

## Smallest experiment worth trying

This is manual, takes about an hour, and needs no Admiral code. The engineer runs it, since this scout may not create codespaces.

1. Add three user secrets scoped to a scratch repo: `CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`), `COPILOT_GITHUB_TOKEN` (a fine-grained PAT with Copilot Requests) and `OPENAI_API_KEY`.
2. Run `gh codespace create -R <scratch> -m basicLinux32gb --idle-timeout 240m --retention-period 24h --default-permissions`, then `gh codespace ssh -c <name>`.
3. Install the three harnesses. For each, check that it starts logged in, and run one tiny task that ends in `git push` plus `gh pr create` using the codespace token.
4. Run a harness inside `tmux` and leave it at a question, silent: does the codespace stop at the timeout? Then leave one printing: does it survive past the timeout? Does an open `gh codespace ssh` session alone keep it awake?
5. Note the create-to-first-prompt time, the `gh codespace list --json` state transitions, and whether a second and third codespace can run at once (the concurrency cap).
6. Delete it.

If that goes well, the next step is a `GOOS=linux` build of Admiral run inside one codespace with Tailscale, paired as a station by hand, to see how many ADR 0054 and 0059 assumptions break.

## Recommendation

**Fold into paired stations, and park it behind two prerequisites that pay off anyway:**

1. a Linux build;
2. token-based harness logins: setup-token, `COPILOT_GITHUB_TOKEN`, API keys.

Don't build an SSH-driven "remote ship" path. It duplicates the session host for a target that dies every 12 hours. If the experiment shows silent waits stop the codespace quickly, and the 12 h wall bites in practice, drop it. In that case, a cheap always-on Linux box or a second Mac as a normal station gives the same off-Mac capacity without the lifecycle fight.

## Open questions

- The Pro price, and whether a personal account's Codespaces budget defaults to $0.
- How many codespaces a personal account may run at once.
- Whether an open SSH session alone, with no output, counts as activity.
- Whether `gh` needs `gh auth refresh -s codespace` before `gh codespace create` works.
- Whether an ADR 0054 station token could bind to something steadier than a tailnet node, for a station whose node is re-created.
- Whether Copilot CLI really ships preinstalled in the default Codespaces image. Secondary sources say so; GitHub's docs don't.

