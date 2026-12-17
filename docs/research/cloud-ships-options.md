# Remote compute for Admiral ships: what's popular and what fits

Scout report, researched 2026-12-16. Read-only: nothing was created, changed or filed. Codespaces is covered only for comparison, since Upwind Unicorn is covering it in depth.

## Bottom line

There are two different ways to run a ship in the cloud, and they don't belong in one integration.

1. **Admiral drives the harness itself on a remote Linux box (a remote host).** The machine runs `admiral` and tmux, and the ship launches exactly as it does today, with its worktree, config homes, hooks, guard, report and findings. Every provider in this group (a plain VM, Fly Sprites, E2B, Daytona, Coder, Codespaces, a self-hosted Actions runner) reduces to the same few operations: create, start, stop or suspend, a shell, and destroy. **This is #1110's station model with a Linux station that Admiral provisions**, and only the provisioning differs per provider.
2. **Admiral is a client of a harness vendor's cloud session (a hosted ship).** This covers Copilot cloud agent, Claude Code on the web and Codex cloud. Admiral can start the task, and sometimes poll or steer it, but it has no hooks, no guard, no config home and no terminal there. The vendor's sandbox enforces policy and its own UI answers the stops. This is a different, thinner kind of ship.

**What I'd try first:** one **headless Linux station on a VM the engineer owns**, joined to the tailnet as a tagged node and paired like a #1110 station. It proves the general remote-host kind with no provider API at all. After that, add on-demand adapters, with Codespaces (GitHub-native, per Upwind Unicorn's findings) and Fly Sprites or E2B as the first candidates.

## 1. How Grok Bot does its cloud work

Sources are the docs, which now live at docs.grok.com; `docs.x.ai/grok-bot` redirects there with a 301.

- **Where it runs:** one persistent cloud computer per user, a Firecracker microVM running Debian, hosted in the US. Each Bot gets its own "screen", and every Bot shares the computer's browser, terminal and `/workspace`. Work continues with the laptop closed. You can't bring your own image or host it yourself. Packages you installed are lost on Update or Reset. ([computer-and-apps](https://docs.grok.com/grok-bot/computer-and-apps), [bot-computers](https://docs.grok.com/grok-bot/security/bot-computers))
- **Coding is handed off** to Grok Build cloud agents. Grok Build is the new name for Cursor, renamed around 2026-11-30 after SpaceX bought it. Each cloud agent runs in its own isolated VM, set up by the agent itself, from a snapshot, or from a Dockerfile in `.cursor/environment.json`. ([how-grok-bot-works](https://docs.grok.com/grok-bot/how-grok-bot-works), [cloud-agent](https://docs.grok.com/build/agents-window/cloud-agent), [The New Stack](https://thenewstack.io/spacex-cursor-grok-build/))
  - The row in #890 that says Grok Bot "hands coding to Cursor cloud agents" should now say Grok Build.
- **How the repo gets there:** an admin connects GitHub, GitLab, Bitbucket or Azure DevOps. The agent clones the repo, works on a branch and opens a PR in each repo it changes. The docs don't say whether GitHub connects as a GitHub App or through OAuth.
- **How logins get in:**
  - Connector OAuth tokens stay on Grok Build's backend, and "the Bot invokes tools without receiving them".
  - Website logins come from a Vault, then 1Password, then a secure form. Values are filled by reference, and browser sessions persist on the computer.
  - API keys are entered on a "secure secret card" and arrive as environment variables. ([vault](https://docs.grok.com/grok-bot/vault))
- **How the user follows and answers it:**
  - Apps for desktop, iOS (iPad included) and Android, plus X Chat, Slack, Teams and voice.
  - You can watch any Bot's screen live and "Take control" for an SSO step, a passkey or a CAPTCHA.
  - An approval card shows when Auto Review doesn't let an action through. Approvals raised by background work expire after about 30 minutes.
  - You get a notification when a Bot finishes or is waiting for you. ([settings-and-notifications](https://docs.grok.com/grok-bot/settings-and-notifications))
  - Cloud agents can also be started over an API (v1 has SSE streaming, follow-ups and steering), and followed from Slack, Teams, Linear or `@build` on GitHub.
- **Plans and privacy:** included with X Premium, Super and Ultra, drawing on a weekly usage pool. Data stays in the US, encrypted with AES-256 at rest. Enterprise admins can set retention from 30 to 365 days. "If the setting can't be verified, Grok Bot doesn't train." ([faq](https://docs.grok.com/grok-bot/faq), [data-and-privacy](https://docs.grok.com/grok-bot/security/data-and-privacy))

**Lessons for Admiral:**
- Grok Bot doesn't run coding agents on its own computer. It hands them to a coding cloud with its own API and VM.
- Its personal computer is persistent, while its coding VMs are per task.
- Credentials stay outside the agent: connectors are proxied, and secrets are filled by reference.

Admiral's remote host would sit between the two: a persistent machine that runs real harness CLIs.

## 2 and 3. The options

"Effort for Admiral" means the work to launch a ship, follow it, answer its stops and get a PR out.

### How Admiral controls a ship today, and what a remote host must carry

I read this from the repo. A ship is a tmux session on the fleet's own tmux server (ADR 0070) in a worktree at `$ADMIRAL_HOME/worktrees/<session>` (`internal/launcher/worktree.go`).

- **Config homes:** each ship gets its own `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `COPILOT_HOME`.
- **Hooks:** the harness's hooks call `admiral hook`, which writes `@admiral-state` and `@admiral-reason` straight into the tmux pane, and `sessionhost` polls them.
- **The guard:** `admiral guard pretooluse` is a PreToolUse hook that refuses merges and reviews.
- **Reports and findings:** files under `$ADMIRAL_HOME/reports/`, pointed to by `ADMIRAL_REPORT` and `ADMIRAL_FINDINGS`.
- **Talking back:** ships reach the server through `ADMIRAL_PORT` and an actor token.
- **Conversations:** read from local transcripts (ADR 0030).

All of that assumes the harness, tmux and Admiral share one filesystem. **So a remote host has to run its own `admiral` next to the ships, as a station. Driving tmux over SSH from the Mac would mean rewriting the hooks, the reports and the conversation readers.** That puts #1110's relay (ADRs 0053–0061) at the center of any remote-host design.

### Comparison table

| Option | Popularity | Price for a moderate user (4 vCPU, 8 GB, ~60 h/mo) | Create and drive | Shell access | Secrets and logins | Time limits | Data and privacy | Effort for Admiral |
|---|---|---|---|---|---|---|---|---|
| **Plain VM on the tailnet** (Hetzner, DigitalOcean, EC2) | Universal | DigitalOcean $48/mo, or about $4 for 60 h if destroyed after use. EC2 c7g.xlarge about $0.145/h. Hetzner CPX32 about €35/mo after the 2026 price rises | Provider API, or none for a long-lived box | Full SSH; Tailscale SSH works from a user node into a tagged one | Whatever Admiral writes: harness logins, `gh` token | None | Your own cloud account and region | **Low–medium.** Needs a Linux headless station, tagged-node pairing and a Linux release |
| **Fly Sprites** | New; on the Thoughtworks Radar Apr 2026 | About $11–20 (CPU billed on use; nothing while asleep) | REST, SDKs, `fly sprites exec` | Plain SSH | Environment variables or files | A detached tmux doesn't count as activity, so auto-sleep must be off or a keep-awake used | iad region only; Sprites 2 not yet SOC 2 | **Medium.** Install Admiral at create; checkpoints keep files, not processes |
| **E2B** | About 15k stars; ships run guides for Claude Code, Codex and Copilot CLI | About $20 of compute, **plus $150/mo Pro** for sessions over 1 h | SDK, CLI, exec and PTY | No built-in SSH (sshd through a WebSocket proxy) | Secrets injected at the egress proxy, plus workload identity | 24 h of continuous running (reset by pause and resume); pause keeps memory, so tmux survives | Bring-your-own-cloud on Enterprise only | **Medium–high.** Pause keeps memory, which suits ships waiting on an answer, but $150 is a high floor |
| **Daytona** | Closed source since 2026-06; $60M Series B | About $20; $200 starting credit | SDK, REST, CLI | `ssh <token>@ssh.app.daytona.io` with short-lived tokens | Daytona secrets | Auto-stop after 15 min idle by default (0 turns it off); org cap of 4 vCPU, 8 GB, 10 GB disk | Bring-your-own-cloud on Enterprise only | **Medium.** Size cap and token re-minting |
| **Modal Sandboxes** | Popular for ML | About $46, less $30 of monthly credit | Python and JS SDKs | Exec; SSH not confirmed | `modal.Secret` | **Hard cap of 24 h** | gVisor or microVM | **High.** SDK-first, and the cap kills long ships |
| **Cloudflare Sandbox** | Growing | About $8–24 plus $5/mo | SDK | Exec only | Bindings | Processes are lost on stop; idle timeout at most 6 h | Each instance a microVM | **Poor fit** |
| **Vercel Sandbox** | Growing | About $13–41 on the $20 Pro plan | SDK, CLI | SSH not confirmed | GitHub clone handled by Vercel | 24 h on Pro | Firecracker microVMs, 19 regions | **High** |
| **Coder** (self-hosted) | About 17.7k stars, active | Free Community edition plus your own compute | `coder create/start/ssh`, REST | Full SSH, and tmux persists | External auth for GitHub, plus agent forwarding | Autostop per template | Fully self-hosted | **Low–medium** for a team that already runs Coder. Overkill for one engineer |
| **Ona (Gitpod)** | 13.8k stars; OpenAI announced it would buy Ona in 2026-06 | **No hosted plan for individuals** ("Ona Cloud is retired"); Enterprise runners in your own cloud | `ona environment create/ssh`, SDKs | SSH | Per user, project or org | Inactivity timeout set by policy | Your own AWS or GCP | **Skip.** Enterprise-only, uncertain future |
| **DevPod** | Upstream stalled since 2025; fork succeeded by Devsy | Free plus your own compute | `devpod up/ssh` | SSH | Forwarded from the client | Provider inactivity timeout | Your own | **Skip as a dependency**; copy its devcontainer-over-SSH pattern instead |
| **Codespaces** (comparison only) | GitHub-native | 4-core $0.36/h, so $21.60 gross; Pro includes 180 core-hours | `gh codespace create/ssh`, REST | `gh codespace ssh` | Codespaces user secrets per repo; `GITHUB_TOKEN` built in | Idle timeout 5–240 min. One source reports a **12-hour maximum lifetime** (unconfirmed; Upwind Unicorn should settle this) | GitHub's cloud | **Medium**, the GitHub-native remote host |
| **GitHub Actions runner** | Universal | Linux 2-core $0.006/min, so $21.60 (Pro includes $18 of usage); 4-core $0.012/min | `workflow_dispatch`, which now returns the run ID | Only through an upterm or Tailscale action; tmate's public server closed in July 2025 | Repo or environment secrets, OIDC | **6 h per job** on GitHub-hosted runners; 5 days self-hosted | The terms forbid "remote desktop" use and work unrelated to the repo, so a long interactive ship is a **gray area** | **Poor** on hosted runners. A self-hosted runner is just a VM |
| **Copilot cloud agent** | GitHub-native | Copilot plan credits: Pro $10 for 1,500, Pro+ $39 for 7,000 (from June 2026) | REST `POST /agents/repos/{o}/{r}/tasks`, `gh agent-task create --follow` | None | An "Agents" secret store; firewall on by default | **59 min per session, not extendable** | GitHub; session logs kept 28 days | **Low to start, poor to control.** States include `waiting_for_user`; steering works through comments; no hooks or guard |
| **Claude Code on the web** | Most-used harness (JetBrains survey 2026) | Included in the Pro or Max plan, with no VM charge | `claude --cloud "task"`, `claude -p --cloud <id>` to send, `--teleport`; scheduled tasks can be fired over REST | None | Network secrets through a proxy; GitHub credentials stay with Anthropic | No stated cap; an idle VM pauses, and the session can be answered until the environment expires | Not available under zero data retention | **Medium–high.** Start and send work, but **no public API to follow a session** |
| **Codex cloud** | Over 5M weekly Codex users | Included in Plus ($20) and Pro, shared with local use | `codex exec --cloud`, `exec resume --cloud` (found in the CLI's source, **not documented**); `@codex` on PRs | None | Network secrets through a proxy | Undocumented; VM state recoverable for 7 days | Separate training toggle | **High and unverified** |
| **Grok Build / Devin APIs** (not Admiral harnesses) | High | API rates / from $20 | Full REST with streaming, steering and `waiting_for_user` | None | Dashboard secrets | Undocumented | Vendor cloud | Not a fit, since neither is an Admiral harness. Their APIs show what "follow and answer" could look like |

Sources for every row are in the Sources section below.

### Ranked shortlist

1. **A headless Linux station on a VM the engineer controls (the generic remote host).**
   - It's the only option where autopilot, the guard, allow rules, the permission log, crew boats, reports and findings, and conversations all keep working, because the ship runs exactly as it does now. Admiral just runs on a different box.
   - It works while the Mac sleeps, which is the Grok Bot parity item #890 marked ❌.
   - It's the cheapest option: from about $4 a month for 60 hours on DigitalOcean, or one always-on box at $35–48 a month.
   - It needs no provider API to start.
2. **Codespaces as the first on-demand adapter for that host (GitHub-native).**
   - `gh codespace create/ssh` and its secrets fit how Admiral already uses `gh`.
   - The idle and lifetime caps need watching; I'll defer to Upwind Unicorn on the details.
3. **Copilot cloud agent as a "hosted ship" kind (GitHub-native, thin).**
   - It's the most programmable of the vendor clouds: a REST start, a state list that includes `waiting_for_user`, a log you can follow with `gh agent-task view --log --follow`, steering by comment, and a native draft PR.
   - Admiral already follows PRs through moor and wake, so a hosted ship could moor onto its PR.
   - The 59-minute cap and having no guard keep it to small tasks.
4. **Fly Sprites or E2B as the cheap on-demand adapter for the remote host.**
   - Sprites has plain SSH and is billed only while running.
   - E2B's pause keeps memory, so a ship waiting on an answer survives, but its $150/mo floor is steep.
   - Daytona is the fallback, if its 4 vCPU / 8 GB cap is enough.
5. **Claude Code on the web as a hosted ship, once Anthropic publishes a way to follow sessions.**
   - Starting and sending already work through `claude --cloud`, and `--teleport` could bring a session back to a local ship.
   - A public list or events API is missing.

**Not recommended:**
- GitHub-hosted Actions runners: 6-hour jobs, a terms-of-service gray area, and attaching takes third-party actions.
- Modal and Cloudflare: hard caps, or processes die when the instance stops.
- Ona and DevPod: Ona is enterprise-only, and DevPod upstream is stalled.
- Codex cloud, until `codex exec --cloud` is documented.

### What each remote-host adapter needs

The remote host would run in this order:
- **Provision:** create the machine and install `admiral`, tmux, `gh`, git and the harnesses.
- **Join:** bring the machine up on the tailnet as a **tagged** node, with an auth key or OIDC.
- **Pair:** pair with the home station.
- **Launch and follow:** the remote station clones under its own clone root (#1110 story 56), launches and follows its own ships, and relays them like any station.

A per-provider adapter then covers create, start, stop, suspend and destroy, plus "keep awake while a ship is underway or Needs you". That last one matters: Sprites, Daytona and Codespaces all sleep on idle, and an idle ship waiting for an answer looks idle to them.

**Logins:** each harness logs in on the remote machine.
- Claude Code: a long-lived token from `claude setup-token`. This is unverified for this use.
- Codex: `codex login` with a device code.
- Copilot and `gh`: a fine-grained GitHub token.

Today a ship borrows the Mac's logins, so the engineer would be putting subscription tokens on a cloud machine. That's a real privacy decision, and Admiral should present it as a Risk-acceptance-style choice per remote host.

## 4. Fit with the paired-servers spec (#1110)

Most of these can be **one generic "remote host" kind with per-provider adapters**, and #1110 already holds most of the design. Ships stay on their station for life (ADR 0059). The station's own fleet, paths, env and clone root run the launch (stories 55–56). Offline handling (ADR 0061) and missing-capability badges (story 80) already describe a sleeping cloud box.

What would have to change:

- **ADR 0054 requires a Mac logged in as the engineer, not tagged.** A cloud host should be a **tagged** node, because:
  - its key shouldn't expire;
  - a leaked box shouldn't carry the engineer's identity.

  So the token-binding rule needs a variant: a "managed station" bound to its tag and node, which the engineer's own station creates and pairs without typing a code.
- **Linux support.**
  - The Go code builds for Linux, and the `ubuntu` CI check runs `make check` there.
  - But ADR 0001 ("served from the Mac") and the release only cover macOS and Windows (ADR 0064).
  - `sessionhost`'s tmux tests are skipped on Ubuntu. I couldn't tell whether a full Linux station works today.
- **Lifecycle the station model doesn't have:**
  - Admiral creates and destroys the machine.
  - It suspends the machine when the station has no ships underway or Needs you.
  - It wakes the machine on launch.

  This fits as a new Settings → Stations row type, "Cloud host (provider)", with a load card in the station picker (stories 44–49) that can say "asleep · wakes on launch".
- **Automation scope.** #1110 keeps routines and autopilot on their own station (story 62). A cloud host with no fleets of its own would get work only by hand launch or through a linked fleet. To get the Grok Bot behavior, where work keeps going while the laptop sleeps, the cloud host would also need to own a fleet with its routines and AdmiralBot. That's a product decision.
- **Hosted ships don't fit the station model.**
  - Copilot cloud agent, Claude Code on the web and Codex cloud have no `admiral` beside the harness.
  - They'd be a separate "hosted ship" kind: Admiral starts the task and polls its state, then shows a Needs you that links out to answer it (or answers by comment on Copilot), and moors on the PR.
  - Each vendor needs its own adapter, and they share little with the remote-host kind beyond the PR side.

## Open questions

- Does Codespaces cap a codespace's lifetime at 12 hours? (one source only; Upwind Unicorn is covering this)
- Does a full Admiral station (sessionhost, hooks, guard) run on Linux today, and what would a Linux release take?
- Is a tagged station acceptable under ADR 0054's threat model, and how is it paired without a person at its screen?
- How should Claude Code log in on a remote box (`setup-token` or an API key), and do the subscription terms allow it on an unattended cloud machine?
- Is there a public API to follow Claude Code cloud sessions? Is `codex exec --cloud` stable? Are Copilot cloud-agent sessions still billed in Actions minutes on top of credits?
- What does a paused E2B sandbox cost? Does a running tmux count as activity for Daytona's idle detection?
- How would GitHub read its Actions terms for an agent session on the repo's own code?

## Sources

- **Grok Bot and Grok Build:**
  - Grok Bot docs: https://docs.grok.com/grok-bot/computer-and-apps , https://docs.grok.com/grok-bot/security/bot-computers , https://docs.grok.com/grok-bot/how-grok-bot-works , https://docs.grok.com/grok-bot/vault , https://docs.grok.com/grok-bot/settings-and-notifications , https://docs.grok.com/grok-bot/faq , https://docs.grok.com/grok-bot/security/data-and-privacy , https://docs.grok.com/grok-bot/routine-triggers
  - Grok Build cloud agents: https://docs.grok.com/build/agents-window/cloud-agent , https://docs.grok.com/build/agents-window/cloud-agent/api/endpoints.md
  - Press: https://thenewstack.io/spacex-cursor-grok-build/
- **Claude Code:** https://code.claude.com/docs/en/claude-code-on-the-web , https://code.claude.com/docs/en/cloud-environments.md , https://code.claude.com/docs/en/routines.md , https://code.claude.com/docs/en/self-hosted-environments , https://code.claude.com/docs/en/zero-data-retention
- **Codex:** https://learn.chatgpt.com/docs/pricing , https://learn.chatgpt.com/docs/environments/cloud-environments , https://developers.openai.com/codex/integrations/github , and the CLI source in openai/codex (`codex-rs/utils/cli/src/cloud_options.rs`)
- **Copilot cloud agent:** https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/use-cloud-agent-via-the-api , https://cli.github.com/manual/gh_agent-task , https://docs.github.com/en/copilot/concepts/agents/coding-agent/about-coding-agent , https://docs.github.com/en/copilot/how-tos/use-copilot-agents/cloud-agent/customize-the-agent-environment , https://docs.github.com/en/copilot/concepts/billing-and-usage/individuals/billing , https://github.blog/changelog/2026-06-04-agent-tasks-rest-api-now-available-for-copilot-pro-pro-and-max
- **Devin:** https://docs.devin.ai/api-reference/v3/sessions/get-organizations-session.md
- **Cloud dev environments:**
  - Ona: https://ona.com/docs/ona/billing/overview , https://openai.com/index/openai-to-acquire-ona , https://ona.com/docs/ona/integrations/cli.md
  - Coder: https://coder.com/pricing , https://coder.com/docs/reference/cli
  - Daytona: https://daytona.io/dotfiles/updates/daytona-is-going-closed-source , https://www.daytona.io/pricing , https://www.daytona.io/docs/en/ssh-access/
  - DevPod: https://github.com/skevetter/devpod
  - Codespaces: https://docs.github.com/en/billing/concepts/product-billing/github-codespaces , https://docs.github.com/en/codespaces/setting-your-user-preferences/setting-your-timeout-period-for-github-codespaces
- **Agent sandboxes:**
  - E2B: https://e2b.dev/pricing , https://docs.e2b.dev/sandbox/persistence , https://docs.e2b.dev/secrets.md
  - Modal: https://modal.com/pricing , https://modal.com/docs/guide/sandbox-lifecycle
  - Fly Sprites: https://fly.io/sprites.md
  - Vercel: https://vercel.com/docs/sandbox/pricing
  - Cloudflare: https://developers.cloudflare.com/containers/pricing/ , https://developers.cloudflare.com/sandbox/concepts/lifetime/
- **VMs and Tailscale:**
  - Fly Machines: https://docs.fly.io/about/pricing
  - DigitalOcean: https://www.digitalocean.com/pricing/droplets
  - Hetzner: https://www.hetzner.com/cloud
  - Tailscale: https://tailscale.com/kb/1068/tags , https://tailscale.com/kb/1193/tailscale-ssh , https://tailscale.com/kb/1276/tailscale-github-action
- **GitHub Actions:** https://docs.github.com/en/actions/reference/limits , https://docs.github.com/en/billing/reference/actions-runner-pricing , https://github.blog/changelog/2026-02-19-workflow-dispatch-api-now-returns-run-ids , https://github.com/owenthereal/upterm , https://docs.github.com/en/site-policy/github-terms/github-terms-for-additional-products-and-features
- **Admiral context:** #890, #1110, ADRs 0001, 0030, 0053–0061, 0064 and 0070, `docs/agents/codebase/launch.md`, `docs/agents/codebase/hooks-and-guard.md`

