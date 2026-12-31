# Which on-demand boxes suit one teammate's job?

Research for [the remote compute map](https://github.com/jbuffin/admiral/issues/1488), read on 2026-12-31 from each vendor's own docs, price lists and terms. The job is one teammate's: a box is created for it, is busy for minutes to a few hours, and is then destroyed. It follows [the sandbox research](https://github.com/jbuffin/admiral/blob/research/sandbox-idle-and-cost/docs/research/sandbox-idle-and-cost.md), which judged boxes on holding a ship overnight, and [the logins research](https://github.com/jbuffin/admiral/blob/research/headless-harness-logins/docs/research/headless-harness-logins.md).

Nothing was created, signed up for or run, so every behavior below is documented, not tested. "Not confirmed" means I found no vendor statement. Readings of terms are mine, not legal advice.

## Recommendation

**Prototype with GitHub Codespaces first, on a 4-core machine.** What ruled it out for ships (a 4-hour idle stop and a 12-hour life) doesn't bite on a job of a few hours, and it needs the least new work:

- **No new vendor.** `gh codespace create`, `ssh`, `cp` and `delete` cover the whole job.
- **The repo and its token come with it.** It clones the repo and carries a token for it.
- **Its terms fit.** They allow developing and testing the repository's own project.
- **It stops itself.** A forgotten box ends by idle timeout or at 12 hours, then deletes itself after the retention period.
- **It is already paid for, up to a point.** GitHub Pro's 180 core-hours cover 45 hours a month on 4 cores, then $0.36 an hour.

Its weak spot is the start. GitHub publishes no time, and suggests a prebuild when a create takes over 2 minutes. **If the prototype finds the start too slow, try Fly Sprites next**: plain SSH, forks of a prepared box, no plan fee and no stated lifetime limit.

**EC2 on demand is the cheap option for volume**, at about $0.15 an hour, once the design is proven. It asks for the most setup.

**Don't use GitHub Actions runners.** The terms forbid using Actions "as a remote desktop or to provision remote desktop services headless or otherwise".

## Comparison

One hour, 4 vCPU and 8 GB unless noted, US East, list price before credits. The arithmetic is [below](#how-the-costs-were-worked-out).

| Box | Create to usable shell | One hour | Lifetime limit | Shell | Do the terms fit an agent session? |
|---|---|---|---|---|---|
| **Codespaces**, 4-core, 16 GB | No published time; prebuilds advised if over 2 min | $0.36, or $0 within the quota | 12 h; idle stop 5–240 min | `gh codespace ssh`, or plain `ssh` through its config | Yes, for work on that repo |
| **Actions**, GitHub-hosted | Not published | $0.36 for **2** cores on a private repo; $0 for 4 cores on a public repo | 6 h a job | None built in | **No**, for an attachable session |
| **EC2 on demand**, `c7g.xlarge` (Arm) | About 10–12 s in a 2021 test, before any setup | $0.15 ($0.19 for x86 `c7i.xlarge`) | None | SSH or Session Manager | No bar found |
| **EC2 spot**, `c7g.xlarge` | Same, if there is capacity | $0.08 ($0.09 x86), price moves | Reclaimed on 2 min notice | Same | No bar found |
| **Fargate** | Tens of seconds to minutes, by image size | $0.16 Arm, $0.20 x86 | None stated | ECS Exec, 20 min idle limit | No bar found |
| **CodeBuild sandbox** | Not published; "may take some time" | $0.18 | 5 min to 36 h | SSH through Session Manager | No bar found, but it is sold for debugging builds |
| **Lambda MicroVMs** (June 2026) | "Near-instant", no figure | $0.50 Arm, $0.59 x86; about $0.22 with a small baseline | **8 h**, counting suspended time | WebSocket shell, "development and troubleshooting" only | Yes: AWS documents coding agents as a use |
| **Fly Sprites 2** (baseline) | Not published; create returns once it runs | **At most $0.33**, billed on use; about $0.11 for a light hour | None stated | Plain SSH, SCP, rsync | Yes: sold for coding agents |
| **E2B** (baseline) | No figure found | $0.33 | 1 h on Hobby, 24 h on Pro ($150 a month) | SSH only through a WebSocket proxy | Yes: sold for agents |
| **Daytona v2** (baseline) | Under 90 ms claimed | $0.33, or $0.23 preemptible | 24 h on Starter | Plain SSH, port 2222 | Yes: sold for agents |

An hour's price matters little here. A hundred one-hour jobs cost about $8 to $60 on anything in the table except E2B Pro, whose plan fee alone is $150. Startup, setup effort and terms decide it.

## Image, secrets and files

| Box | Preparing an image with the harnesses | Secrets in | Files in and out |
|---|---|---|---|
| Codespaces | Dev container in the repo, optionally prebuilt by a GitHub Actions workflow | User secrets, chosen per repo: up to 100, 48 KB each, as environment variables | Repo cloned for you; `gh codespace cp`; git |
| Actions | Install in each job, or cache. Custom images need larger runners (Team or Enterprise Cloud) | Repo, environment or organization secrets, 48 KB each | Checkout; artifacts |
| EC2 | Your own AMI, plus user data up to 16 KB | IAM role reading Parameter Store or Secrets Manager. Not user data | SCP, S3, git |
| Fargate | Your container image, in a registry | Task definition reads Secrets Manager or Parameter Store | S3 or git; no copy command |
| CodeBuild sandbox | Your image, with the SSM agent in it | Project environment variables, or from Parameter Store or Secrets Manager | Over SSH; S3; git |
| Lambda MicroVMs | Dockerfile in a zip on S3. AWS snapshots it **with processes running** | Execution role reads Parameter Store at start; 4,096-character start payload. Never in the image, since every box shares it | Through your own HTTPS service, S3 or git |
| Sprites | Your own `linux/amd64` image, or set one box up, checkpoint it and fork it | Connectors add a credential outside the box; otherwise write a file or variable over SSH | SCP, SFTP, rsync, `git push` into the box |
| E2B | Template | Environment variables, or secrets added by an outbound proxy (10 on Hobby) | SDK file calls; SCP through the proxy |
| Daytona v2 | Image or a memory snapshot | Placeholder in the box, real value swapped in by an outbound proxy | SCP and SFTP; SDK file calls |

Every row still needs the harness logins from [the logins research](https://github.com/jbuffin/admiral/blob/research/headless-harness-logins/docs/research/headless-harness-logins.md): `CLAUDE_CODE_OAUTH_TOKEN`, `COPILOT_GITHUB_TOKEN`, a Codex API key and `GH_TOKEN`, read from the box's environment and never stored by Admiral. Codex hook trust has to be given again on each new box. The proxy style of secret keeps the token out of the agent's reach, but whether each harness accepts a placeholder token at login is not confirmed.

## GitHub

### Codespaces

- **Lifetime.** "A codespace has a maximum lifetime of 12 hours", even in active use, and stopping it ends its processes ([lifecycle](https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle)).
- **Idle.** The stop is 30 minutes by default and can be set from 5 to 240 minutes. Terminal input or output resets it ([timeout](https://docs.github.com/en/codespaces/setting-your-user-preferences/setting-your-timeout-period-for-github-codespaces)). Whether output inside a **detached** tmux counts is not confirmed. With `--idle-timeout 240m`, a job under four hours is safe either way.
- **Start.** "If it currently takes more than 2 minutes to create a codespace for a repository, you are likely to benefit from using prebuilds" ([prebuilds](https://docs.github.com/en/codespaces/prebuilding-your-codespaces/about-github-codespaces-prebuilds)). By default a prebuild reruns on every push and uses Actions compute and storage, so a scheduled one suits a busy repo better.
- **Cost.** 4-core is $0.36 an hour. Pro includes 180 core-hours and 20 GB-month ([billing](https://docs.github.com/en/billing/concepts/product-billing/github-codespaces)). An organization's repo may follow its own policy and billing.
- **Secrets.** Codespaces secrets are exported "into the user's terminal session" ([secrets](https://docs.github.com/en/codespaces/managing-your-codespaces/managing-your-account-specific-secrets-for-github-codespaces), [security](https://docs.github.com/en/codespaces/reference/security-in-github-codespaces)). Whether a one-shot `gh codespace ssh -- command` sees them is not confirmed. The built-in `GITHUB_TOKEN` can also shadow a harness login, so set `COPILOT_GITHUB_TOKEN`.
- **Cleanup.** `--retention-period` deletes a stopped codespace, **unpushed work included** ([automatic deletion](https://docs.github.com/en/codespaces/setting-your-user-preferences/configuring-automatic-deletion-of-your-codespaces)).
- **Parallel boxes.** There are caps on how many can run at once, and GitHub doesn't publish them ([lifecycle](https://docs.github.com/en/codespaces/about-codespaces/understanding-the-codespace-lifecycle)). This matters for a ship with several teammates.
- **Terms.** Not for "any other activity unrelated to the development or testing of the software project associated with the repository", nor for activity that burdens GitHub's servers out of proportion ([terms](https://docs.github.com/en/site-policy/github-terms/github-terms-for-additional-products-and-features)). A teammate working on that repo fits. Reviewing repo A from repo B's codespace doesn't.

### Actions runners

- **Size and price.** A private repo gets 2 cores at $0.006 a minute. A public repo gets 4 cores and 16 GB free. 4-core larger runners are $0.012 a minute on x64 and $0.008 on Arm, only on Team and Enterprise Cloud, and aren't free for public repos ([runners](https://docs.github.com/en/actions/reference/runners/github-hosted-runners), [prices](https://docs.github.com/en/billing/reference/actions-runner-pricing)).
- **Limits.** 6 hours a job, or 5 days on a self-hosted runner ([limits](https://docs.github.com/en/actions/reference/limits)).
- **Terms.** Actions "should not be used for … use as a remote desktop or to provision remote desktop services headless or otherwise", nor "as part of a serverless application", "regardless of whether an Action is using self-hosted runners" ([terms](https://docs.github.com/en/site-policy/github-terms/github-terms-for-additional-products-and-features)). An unattended agent run in a workflow is different and common. A box Admiral dispatches, holds open and attaches to is too close to what is banned.

### Copilot cloud sandboxes

GitHub's own agent boxes: 4 vCPU and 16 GB cost about $0.52 an hour, from the same pool as Actions ([billing](https://docs.github.com/en/billing/concepts/product-billing/cloud-and-local-sandboxes)). "You don't create or manage cloud sandboxes yourself", and they run Copilot sessions only ([about](https://docs.github.com/en/copilot/concepts/security-governance-and-network-settings/about-cloud-sandboxes)). They are a hosted ship, not a box for any harness.

## AWS

New accounts get low quotas: 5 vCPUs of standard on-demand EC2 by default, which is one 4 vCPU box ([EC2 quotas](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-on-demand-instances.html)). I found nothing in the [acceptable use policy](https://aws.amazon.com/aup/) or [service terms](https://aws.amazon.com/service-terms/) against an agent session.

- **EC2 on demand.** A plain VM with no lifetime limit, billed per second with a 60-second minimum. AWS says only "typically … less than 10 minutes" to begin booting ([FAQ](https://aws.amazon.com/ec2/faqs/)). A FreeBSD developer's own [2021 benchmark](https://www.daemonology.net/blog/2021-08-12-EC2-boot-time-benchmarking.html) had SSH open in about 10–12 seconds on Debian, Amazon Linux 2 and Ubuntu 20.04. A prepared AMI's first boot may be slower. Set the shutdown behavior to terminate, so a box that powers itself off is [deleted, not stopped](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/Using_ChangingInstanceInitiatedShutdownBehavior.html). Admiral would need an AMI, a network, an IAM role and a cleanup for lost boxes.
- **EC2 spot.** About half the price. AWS can take it back with a [two-minute notice](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/spot-instance-termination-notices.html), given on a best-effort basis. Fine for a test run that can start over, poor for a conversation.
- **Fargate.** Billing starts at the image pull. In AWS's [own example](https://aws.amazon.com/blogs/aws/aws-fargate-enables-faster-container-startup-using-seekable-oci/) a large image started in 129 seconds, or 60 with lazy loading. The shell is [ECS Exec](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs-exec.html), whose 20-minute idle limit "can't be changed". It's a container, not a VM, and costs slightly more than EC2.
- **CodeBuild sandbox.** A surprise: 4 vCPU and 8 GB for $0.18 an hour, with [SSH](https://docs.aws.amazon.com/codebuild/latest/userguide/sandbox-ssh-tutorial.html) and a timeout of [up to 36 hours](https://docs.aws.amazon.com/codebuild/latest/APIReference/API_Sandbox.html). It is documented only to "[debug a build](https://docs.aws.amazon.com/codebuild/latest/userguide/sandbox.html)", so building on it is a risk. Default build concurrency can be [as low as 1](https://docs.aws.amazon.com/codebuild/latest/userguide/limits.html); whether sandboxes share that quota is not confirmed.
- **Lambda MicroVMs.** The newest fit, [launched June 2026](https://aws.amazon.com/about-aws/whats-new/2026/06/aws-lambda-microvms). Each box resumes from a snapshot with its processes already running, and bursts to four times its baseline. AWS documents [sandboxed coding agents](https://docs.aws.amazon.com/lambda/latest/dg/microvms-integrations-github-workflows.html) on it. Three things hold it back as a first prototype:
  - The only way in is an HTTPS endpoint with a token. The built-in shell shouldn't be attached "[to production MicroVMs](https://docs.aws.amazon.com/lambda/latest/dg/microvms-networking.html)".
  - Under an idle policy, only traffic through that endpoint counts as activity, so a busy but quiet box [can be suspended](https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html). Leave the policy off.
  - 8 hours is a hard end, [suspended time included](https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html).
- **Bedrock AgentCore Runtime.** Also has [interactive shells](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-get-started-command-shell.html) and an [8-hour limit](https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/runtime-lifecycle-settings.html) on its microVMs. It expects your agent to be packaged as its service, and its [Arm rates](https://aws.amazon.com/bedrock/agentcore/pricing/) are above Lambda MicroVMs'. No reason to prefer it here.

## The sandboxes, as the baseline

Two of these changed after the sandbox research was written, so its figures for them need care:

- **Fly Sprites 2.** Plain SSH, SCP and rsync ([SSH](https://docs.fly.io/sprites/sprites-2/ssh.md)), your own image ([quickstart](https://docs.fly.io/sprites/quickstart.md)) or [a fork](https://docs.fly.io/sprites/concepts/checkpoints.md) of a prepared box.
  - It sleeps 30 seconds after the last activity, and background processes don't count. **Create it with auto-idle off**, or a detached teammate freezes mid-job ([always on](https://docs.fly.io/sprites/keeping-sprites-running.md)).
  - An idle Sprite is now suspended **with its memory** by default, not just "warm" ([lifecycle](https://docs.fly.io/sprites/concepts/lifecycle.md)).
  - A one-shot command over SSH stops after 30 seconds unless given up to 10 minutes, so start the harness in tmux.
  - It bills CPU and memory actually used. The Free plan includes $5 a month with a card, and 3 Sprites. It runs in Virginia only and isn't in Fly's SOC 2 report yet ([overview](https://docs.fly.io/sprites/sprites-2/overview.md)).
- **Daytona v2.** Linux sandboxes are now all VMs. Its limits are up to 64 cores and 128 GiB, not the older 4 vCPU and 8 GB, with 24-hour sessions on Starter ([limits](https://www.daytona.com/docs/limits.md)). The default lifetime is 5 minutes, after which the box is deleted, so set it ([Linux sandboxes](https://www.daytona.com/docs/linux-sandboxes.md)). New accounts get up to $200 in credit ([pricing](https://www.daytona.com/pricing)). The [terms](https://www.daytona.com/terms-of-service) bar use "in relation to a competitive product or service", which Admiral isn't on my reading.
- **E2B.** Hobby caps a run at 1 hour, too short for this job without a pause, and Pro is $150 a month ([billing](https://docs.e2b.dev/billing.md)). Plain SSH needs [a proxy in the template](https://docs.e2b.dev/sandbox/ssh-access.md).

## How the costs were worked out

AWS rates are from its public price lists for `us-east-1` ([Lambda](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AWSLambda/current/us-east-1/index.csv), [ECS](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/us-east-1/index.csv), [CodeBuild](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/CodeBuild/current/us-east-1/index.csv)) and the data behind its [on-demand](https://aws.amazon.com/ec2/pricing/on-demand/) and [spot](https://aws.amazon.com/ec2/spot/pricing/) pages.

| Box | Sum | Total |
|---|---|---|
| Codespaces 4-core | published rate | $0.360 |
| Actions, 2-core private | 60 × $0.006 | $0.360 |
| Actions, 4-core larger | 60 × $0.012 x64; 60 × $0.008 Arm | $0.720; $0.480 |
| Copilot sandbox, 4 vCPU and 16 GB | 3,600 × (4 × $0.000024 + 16 × $0.000003) | $0.518 |
| EC2 extras | IPv4 $0.005 + 20 GB gp3 at $0.08 a month ÷ 720 h | $0.007 |
| EC2 on demand | $0.1450 (`c7g`) or $0.1785 (`c7i`) + extras | $0.152; $0.186 |
| EC2 spot, on the day read | $0.0682 or $0.0839 + extras | $0.075; $0.091 |
| Fargate Arm | 4 × $0.03238 + 8 × $0.00356 + $0.005 IPv4 | $0.163 |
| Fargate x86 | 4 × $0.04048 + 8 × $0.004445 + $0.005 IPv4 | $0.203 |
| CodeBuild sandbox, medium | 3,600 × $0.00005 | $0.180 |
| Lambda MicroVM, Arm, 4 vCPU baseline | 3,600 × (4 × $0.0000276944 + 8 × $0.0000036667) | $0.504 |
| Lambda MicroVM, x86, same | 3,600 × (4 × $0.0000326557 + 8 × $0.0000043235) | $0.595 |
| Lambda MicroVM, Arm, 1 vCPU and 2 GB baseline, at 4 vCPU and 8 GB for a quarter of the hour | average 1.75 vCPU and 3.5 GB at the Arm rates | $0.221 |
| Sprites, all 4 CPUs and 8 GB in use | 4 × $0.0385 + 8 × $0.021875 + 5 GB hot disk × $0.000683 | $0.332 |
| Sprites, light hour (a quarter of the CPU, 3 GB) | 1 × $0.0385 + 3 × $0.021875 + the same disk | $0.108 |
| E2B | 3,600 × (4 × $0.000014 + 8 × $0.0000045) | $0.331 |
| Daytona preemptible | 2 cores × $0.0706 + 8 × $0.0113 | $0.232 |
| Daytona on demand | the preemptible sum ÷ 0.7 | $0.331 |

Notes:

- A Daytona core is 2 vCPUs. Its page shows two price tabs. I read $0.0706 as the preemptible price because the page says preemptible is 30% off, and undoing that gives, to rounding, the on-demand rates in the earlier research.
- Left out: Lambda's snapshot reads (under a cent a launch), storage of images, data transfer and model usage.
- The light Sprites hour and the burst MicroVM hour are made-up mixes to show how billing on use behaves, not measurements.

## Not confirmed

1. How long Codespaces takes from create to a shell, with and without a prebuild.
2. How many codespaces a personal account can run at once.
3. Whether output in a detached tmux resets the Codespaces idle timer, and whether one-shot SSH commands see Codespaces secrets.
4. Create times for Sprites, E2B, Lambda MicroVMs and CodeBuild sandboxes, and any current AWS figure for EC2. Daytona's 90 ms is its own claim.
5. Whether a harness works with a proxied placeholder instead of a real token.
6. Whether AWS minds a CodeBuild sandbox used for something other than debugging a build.
7. Whether Sprites has an unstated lifetime limit.

## What the first prototype should measure

By hand, on a scratch repo, with a 4-core codespace, `--idle-timeout 240m` and `--retention-period 1h`:

1. Create to first shell, and to a harness prompt, three times without a prebuild and three with.
2. A harness in tmux, disconnected, busy for longer than a deliberately short idle timeout: does it live?
3. A brief copied in with `gh codespace cp`, a commit pushed, the report copied out, the box deleted.
4. How many can run at once before GitHub refuses.

If create to prompt stays above about two minutes with a prebuild, repeat the same steps on a Sprite forked from a prepared one.
