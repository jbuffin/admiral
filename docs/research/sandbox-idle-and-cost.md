# Which on-demand sandboxes keep a silent tmux ship alive, and at what cost?

Research for the "ships run on remote compute" map, researched 2026-12-16 against each vendor's own docs and pricing pages. It follows up the open questions in [the options findings](https://github.com/jbuffin/admiral/blob/research/cloud-ships-scouts/docs/research/cloud-ships-options.md) and [the Codespaces findings](https://github.com/jbuffin/admiral/blob/research/cloud-ships-scouts/docs/research/cloud-ships-codespaces.md). Where a doc was silent, this says "not confirmed" rather than guessing.

## Bottom line

- **No sandbox treats a silent tmux as activity.** Sprites, Daytona and Codespaces all go idle on a ship that sits at Needs you, and E2B only follows a timeout. Something has to change: either Admiral holds the box awake, or the box pauses with its memory kept and wakes when the answer comes.
- **Three of them can pause with memory kept, so the tmux and the harness survive the wait:** E2B (pause), Daytona (pause, VM sandboxes only) and Fly Sprites (a "warm" sleep, though it can drop to a "cold" one that loses processes). That points to a shape where **Needs you lets the box sleep, and answering wakes it**. A paused box costs about nothing.
- **Codespaces can't hold a ship overnight.** Its idle stop is at most 4 h, its hard lifetime is 12 h, and a stop kills processes.
- **A self-hosted Actions runner adds nothing over the VM under it.** The runner is free and a job may run for 5 days, but the VM has no idle problem to begin with. The runner is only a way to launch a job, not a host.
- **Cost for the moderate month is about $15–35 everywhere except E2B Pro** (about $165, because of the $150 plan fee). Daytona is about $15 and covered by its $200 starting credit for about a year. E2B's free Hobby plan is about $15, covered by its one-time $100 credit, but it caps a sandbox at 1 h of continuous running.

## The moderate month

About three ships a day, each working for an hour, and about one a night left waiting on an answer for 12 h. That is **90 working hours and 360 waiting hours** a month. Each ship gets one box sized at **2 vCPU, 4 GiB RAM and 10 GB disk**.

| Host | Working (90 h) | Waiting (360 h) | Plan floor | **Month** | Credits |
| --- | --- | --- | --- | --- | --- |
| **Fly Sprites**, warm sleep while waiting | $14.81 at most (CPU is billed on use, so likely less) | Storage only, about $0.20 cold | None | **about $15–18** | $5 of usage a month on Fly's Free plan |
| Fly Sprites, held awake with a task | $14.81 | Memory in use, for example 2 GB: $15.75 | None | about $33 | same |
| **E2B Pro**, paused while waiting | $14.90 | $0 compute; disk is free | **$150** | **about $165** | none on Pro |
| E2B Hobby, paused while waiting | $14.90 | $0 | $0 | about $15 | one-time $100, so about 6 months |
| **Daytona**, VM sandbox paused while waiting | $14.90 | Disk only: about $0.40 (first 5 GiB free) | None stated | **about $15** | one-time $200, so about a year |
| Daytona, auto-stop off and left running | $14.90 | $59.62 | None stated | about $75 | same |
| **Codespaces**, 4-core | $16.20 (360 core-hours, less Pro's 180) | **Not possible**: stops after at most 4 h idle and 12 h of life | GitHub Pro | **about $16**, but overnight waits die | 180 core-hours a month on Pro |
| Codespaces, 2-core | $0 (exactly Pro's 180 core-hours) | Not possible | GitHub Pro | $0, but with the same wall | same |
| **Self-hosted runner** on the engineer's Linux box | $0 | $0 | None | **$0** plus power | n/a |
| Self-hosted runner on a rented VM, always on | from €5.49 a month for Hetzner's smallest shared plan; about €35 for a 4 vCPU / 8 GB Hetzner box, or $48 at DigitalOcean (from the options findings) | included | VM price | **about $6–50** | n/a |

How the numbers were worked:

- Sprites: 2 × $0.0385 per CPU-hour plus 4 × $0.021875 per GB-hour, which is $0.1645 an hour while awake. Hot storage is $0.000683 per GB-hour while awake and cold is $0.000027.
- E2B: 2 × $0.000014 per vCPU-second plus 4 × $0.0000045 per GiB-second, which is $0.1656 an hour.
- Daytona: 2 × $0.0504 per vCPU-hour plus 4 × $0.0162 per GiB-hour, which is $0.1656 an hour. Disk is $0.000108 per GiB-hour after the first 5.
- Codespaces: $0.09 per core-hour.

All three sandboxes cost about the same per working hour. They differ in what a wait costs and in the plan floor.

## Per host

### Fly Sprites

- **Activity.** These count: active exec or console commands, open TCP connections, running TTY sessions, active Services with open connections, and (on the Sprites page) output to an exec'd process's stdout. **"Redirecting to a file or detaching tmux doesn't count."** ([sprites.md](https://fly.io/sprites.md), [working with Sprites](https://docs.fly.io/sprites/working-with-sprites))
- **Sleep.** When activity stops, a Sprite goes `warm`. On a warm sleep "the VM suspends, and process state is preserved. A warm-paused agent loop resumes its work on wake; a cold one starts over." If it stays idle long enough it goes `cold`, where "in-memory state is dropped" and a wake takes 1–2 s. **"Open TCP connections drop on the pause, even on warm."** The docs give no time for warm to turn cold, so a ship waiting overnight may or may not still be in memory in the morning. Not confirmed. ([keeping Sprites running](https://docs.fly.io/sprites/keeping-sprites-running))
- **Sprites 2** can suspend memory only for Sprites with 16 GB of RAM or less. It runs in Virginia (`iad`) only. ([Sprites 2 overview](https://docs.fly.io/sprites/sprites-2/overview))
- **Keeping it awake.** A task through `POST /v1/tasks` on `/.sprite/api.sock` lasts at most 1 h and must be refreshed by a heartbeat. Sprites 2 adds `sprite-env keep-awake --for 30m`. The overview says auto-sleep can be turned off ("Always-on Sprites"), but no page I reached says how. ([keeping Sprites running](https://docs.fly.io/sprites/keeping-sprites-running), [sprites.md](https://fly.io/sprites.md))
- **Waking.** An incoming HTTP request or a command wakes a Sprite, in about 100–500 ms warm. ([working with Sprites](https://docs.fly.io/sprites/working-with-sprites))
- **Cost.** CPU, memory and hot storage are billed only while awake. "There's no separate Sprites plan to buy." Sprites 2 bills memory on what the VM uses, up to 16 GB. ([sprites.md](https://fly.io/sprites.md), [Sprites 2 overview](https://docs.fly.io/sprites/sprites-2/overview))
- **SSH.** Plain SSH: `ssh my-org@sprites.dev` for the control plane and `NAME--default--my-org@sprites.dev` for a Sprite's shell, with SCP, SFTP and rsync. ([Sprites 2 getting started](https://docs.fly.io/sprites/sprites-2/getting-started.md))
- **Installing Admiral.** There is no create-time hook. Create the Sprite, then run the install with `fly sprites exec` or over SSH. Sprites 2 can fork a Sprite (the disk, not memory), so a base Sprite with Admiral installed can be forked for each ship. An Admiral station process belongs in a Service, which "auto-restart[s] whenever your Sprite wakes up." ([sprites.md](https://fly.io/sprites.md), [agent-ready](https://fly.io/sprites/agent-ready.md))

### E2B

- **Activity.** E2B doesn't detect activity at all. A sandbox lives until its timeout, which defaults to 5 minutes and is reset with `setTimeout()`. Running processes don't extend it. ([sandbox lifetime FAQ](https://docs.e2b.dev/faq/sandbox-lifetime))
- **Pause.** Pausing saves the filesystem and memory, including "all running processes, loaded variables, data". With `onTimeout: 'pause'` and `autoResume: true`, a sandbox pauses at its timeout and **resumes on the next SDK call or HTTP request**. "A run that is still going when the sandbox pauses continues after resume." Pausing takes about 4 s per GiB of RAM, and resuming about 1 s. Paused sandboxes are kept indefinitely unless a retention is set. ([persistence](https://docs.e2b.dev/sandbox/persistence), [coding agents](https://docs.e2b.dev/use-cases/coding-agents))
- **Continuous running cap.** 1 h on Hobby and 24 h on Pro. "After a sandbox is paused and resumed, the continuous runtime limit is reset." The docs don't say whether hitting the cap kills the sandbox or pauses it, or whether Hobby can pause at all. Not confirmed. ([persistence](https://docs.e2b.dev/sandbox/persistence), [coding agents](https://docs.e2b.dev/use-cases/coding-agents))
- **Cost.** "While a sandbox is paused it is not billed for compute." The pricing page lists disk as free (10 GiB on Hobby, 20 GiB on Pro). Pro is "$150 monthly plan fee, plus usage". Hobby is $0 with a one-time $100 credit. ([pricing](https://e2b.dev/pricing), [sandbox lifetime FAQ](https://docs.e2b.dev/faq/sandbox-lifetime))
- **SSH.** Not built in. You add OpenSSH and websocat to a template and connect through a WebSocket `ProxyCommand`. ([SSH access](https://docs.e2b.dev/sandbox/ssh-access))
- **Installing Admiral.** Bake it into a custom template, then clone the repo and start things with commands after create. Note that the SDK kills a command after 60 s by default, even in the background, unless `timeoutMs: 0` is set. ([coding agents](https://docs.e2b.dev/use-cases/coding-agents))

### Daytona

- **Activity.** Auto-stop defaults to 15 min and 0 turns it off. "The auto-stop triggers even if there are internal processes running in the sandbox." Only external interactions reset the timer: lifecycle updates, requests through a preview URL, **active SSH connections**, and Toolbox API requests. A tmux session doesn't reset it. ([sandboxes](https://daytona.io/docs/en/sandboxes.md))
- **Stop and pause.** Stopping keeps the filesystem and clears memory, so tmux and the harness die. **Pause is for VM sandboxes only**: "the filesystem and memory state are preserved, and CPU is no longer consumed". A non-ephemeral VM sandbox auto-pauses after 60 min by default. Auto-pause and auto-stop are mutually exclusive. Container sandboxes can't pause, and after 7 days stopped they are archived. ([sandboxes](https://daytona.io/docs/en/sandboxes.md))
- **Cost.** Running sandboxes bill for every reserved resource. Stopped and paused sandboxes bill "reserved disk only", and archived ones aren't billed. There's no stated plan floor, and new accounts get a $200 credit. ([billing](https://www.daytona.io/docs/billing/), [pricing](https://www.daytona.io/pricing))
- **Size cap.** An organization's sandbox maximum is 4 vCPU, 8 GB RAM and 10 GB disk. ([sandbox management](https://www.daytona.io/docs/en/sandbox-management/))
- **SSH.** Plain `ssh <token>@ssh.app.daytona.io`. Tokens expire after 60 min by default (`expires_in_minutes` changes that). An open SSH connection resets auto-stop. ([SSH access](https://www.daytona.io/docs/en/ssh-access/), [sandboxes](https://daytona.io/docs/en/sandboxes.md))
- **Installing Admiral.** Bake it into a snapshot (image), or install through the SDK or SSH after create.
- **Not confirmed.** Whether VM sandboxes are open to a pay-as-you-go account, and whether the org cap applies per sandbox or in total.

### Self-hosted GitHub Actions runner on a cheap VM

- Self-hosted runners "remain free" and don't use up included minutes ([Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions)). GitHub announced a $0.002 a minute charge for them in December 2025 and then postponed it ([changelog](https://github.blog/changelog/2025-12-16-coming-soon-simpler-pricing-and-a-better-experience-for-github-actions/)). Today's billing docs list them as free.
- A job may run for 5 days, may queue for 24 h, and a workflow run may last 35 days ([limits](https://docs.github.com/en/actions/reference/limits)).
- **Idle isn't an issue.** The VM is always on, so a silent tmux sits there for free. A ship launched as a job would end with the job, though, so a Needs you that lasts longer than 5 days is lost, and the job model adds nothing a station on the same VM doesn't already have.
- SSH and installing Admiral are whatever the VM offers: SSH over the tailnet, and cloud-init or a one-time install. The engineer's own Linux host (or a VM on it) costs nothing.

### Codespaces (comparison)

- Terminal input or output resets the idle timer, so a silent wait times out after at most 240 min. "A codespace has a maximum lifetime of 12 hours". Stopping kills processes. ([timeout](https://docs.github.com/en/codespaces/setting-your-user-preferences/setting-your-timeout-period-for-github-codespaces), [lifecycle](https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle), as recorded in the Codespaces findings)
- A 4-core is $0.36 an hour, and Pro includes 180 core-hours a month ([billing](https://docs.github.com/en/billing/concepts/product-billing/github-codespaces)).
- SSH is `gh codespace ssh` (or `--config` for plain ssh). Admiral installs through a devcontainer feature or `postCreateCommand`, with an optional prebuild.

## What this means for Admiral's design

1. **Let the box sleep on Needs you, and wake it on the answer.** A ship's hooks already report Needs you before it goes silent. If the station then lets its box pause (E2B, a Daytona VM) or warm-sleep (Sprites), the wait costs storage only. Answering is an HTTP request or API call that wakes the box, and then the usual `send-keys`. E2B's `autoResume` and Sprites' wake-on-request make the wake implicit.
2. **The station's own link to the Mac drops on a pause.** Sprites says so outright, and on E2B "clients disconnect". The paired-server relay has to treat "station asleep" as a normal state and not as lost.
3. **Holding a box awake costs memory-hours.** On Sprites a heartbeat task costs about $16 a month for these waits. On Daytona with auto-stop off it costs about $60.
4. **Admiral's own connections may hold a box awake.** Open TCP connections count on Sprites, and an open SSH session counts on Daytona. A tailnet daemon or the station's relay socket could keep a box up all night by accident. Not confirmed for either.

## Open questions this raised

- Does a harness (Claude Code, Codex, Copilot CLI) sitting at a question survive a memory-preserving pause and resume, given its API connections and MCP servers drop? Only a test can answer this.
- How long does a Sprite stay warm before it goes cold? The docs don't say. It decides whether an overnight wait on Sprites survives.
- Can E2B's Hobby plan pause, and does hitting the 1 h cap kill the sandbox or pause it? If it pauses, a free plan could hold ships by cycling pause and resume.
- Are Daytona VM sandboxes open to a pay-as-you-go account?
- Would tailscaled (or the station's relay) inside a sandbox count as activity and keep it awake?
