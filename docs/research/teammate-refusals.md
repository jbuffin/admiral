# Teammate refusals still in the skills (refusals 4–7)

Question ([#1218](https://github.com/jbuffin/admiral/issues/1218)): which of the teammate refusals that [Map: Copilot and Codex ships at parity with Claude](https://github.com/jbuffin/admiral/issues/1190) lists as 4–7 are still on jbuffin/skills main, now that [skills#253](https://github.com/jbuffin/skills/issues/253) is closed? And does agent-teammates still pass `bash` to Copilot's `--available-tools` on Windows?

Source: jbuffin/skills `main` at **`1cfe42f954c0893a3584c541779f5a99d33e70d8`** ("Release skills (#249)", 2026-11-24). Paths below are relative to `skills/engineering/`. Links point at that commit.

## Short answer

All four refusals are still there, and so is `bash`. skills#253 shipped no code: it was a decision issue, closed on 2026-12-03 with a "Resolved" comment that says the change "goes out as its own build issue and release". No merged PR or commit references #253, the newest merged PR is #249 (2026-11-25, before #253 was opened), and no build issue for it exists yet (searched open and closed issues and PRs in jbuffin/skills).

| # | Still present | Where | Trigger | What a Codex or Copilot teammate does |
|---|---|---|---|---|
| 4 | Yes | `agent-teammates/scripts/team-env.zsh:23-24` | `ADMIRAL_SHIP` set and `ADMIRAL_AUTOPILOT=1` and harness is not `claude` | Runs hidden on its own driver (`codex exec` / `copilot -p`), writers included. No message. |
| 5 | Yes | `agent-teammates/scripts/drivers/admiral/launch:9-20` | Inside a ship, `--read-only`, harness is not `claude` | Runs hidden on its own driver; id goes to `admiral-delegated`. With `--member` it stops instead (line 11). |
| 6 | Yes | `agent-teammates/scripts/launch-teammate.sh:59-64` | `--member` with no ship, or under autopilot (Codex/Copilot), or `--read-only` (Codex/Copilot) | Stops with exit 5 and a reason, telling the caller to relaunch with `--role` and the member's instructions in the prompt. The relaunch then runs hidden without the member's skills. |
| 7 | Yes | `commodore/references/harness-copilot.md:65` | Any unattended run on Copilot | The coordinator must put the risk in the decision batch; the review mission and untrusted-comment PR-feedback units are ruled out unless the engineer accepts. Under autopilot it is a high-stakes call, which stops the run with a question item. |
| shell | Yes, `bash` everywhere | `drivers/copilot/lib.zsh:32,36`, `drivers/admiral/launch:56` | Every Copilot teammate, any OS | No platform branch; on Windows every Copilot teammate has no shell. |

## 4. Under autopilot, a Codex or Copilot teammate runs hidden

[`agent-teammates/scripts/team-env.zsh:21-24`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/team-env.zsh#L21-L24):

```zsh
  HARNESS_DRIVER=$TEAM_SCRIPTS/drivers/$h   # the teammate's harness's own driver; the admiral driver defers to it
  DRIVER=$HARNESS_DRIVER
  # under autopilot Admiral refuses codex and copilot boats, so those keep their own driver
  [[ -n $ADMIRAL_SHIP && ( $h == claude || $ADMIRAL_AUTOPILOT != 1 ) ]] && DRIVER=$TEAM_SCRIPTS/drivers/admiral
```

- **Condition:** `ADMIRAL_SHIP` non-empty, `ADMIRAL_AUTOPILOT=1`, teammate harness `codex` or `copilot`.
- **Effect:** `DRIVER` stays `drivers/<h>`, so the launch never reaches `admiral crew launch`. The teammate runs as a headless background process, writers included, and nothing is printed about it. This is quiet: the selection happens in `select_driver` with no output.
- The docs say the same: `SKILL.md:66` ("under `ADMIRAL_AUTOPILOT=1` Admiral refuses Codex and Copilot boats, so those harnesses run headless as outside a ship"), `references/harness-copilot.md:129` and `references/harness-codex.md:168` ("every teammate stays headless, writers included").
- skills#253's resolution planned a Windows-only stop in the admiral driver's `available` until [admiral#1152](https://github.com/jbuffin/admiral/issues/1152) ships. Not found: [`drivers/admiral/available`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/drivers/admiral/available) has no autopilot or platform check, and under autopilot that driver is never selected for Codex or Copilot anyway.

## 5. A read-only Codex or Copilot teammate always runs hidden

[`agent-teammates/scripts/drivers/admiral/launch:9-20`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/drivers/admiral/launch#L9-L20):

```zsh
# a read-only Codex or Copilot teammate runs headless on its own driver, so its read-only guarantee holds and it needs no admiral
if [[ -n $RO && $TH != claude ]]; then
  [[ -z $MEMBER ]] || { echo "crew member $MEMBER needs an Admiral crew boat, and a read-only $TH teammate runs headless on its own driver"; exit 5; }
  [[ -x $HARNESS_DRIVER/launch ]] || { echo "harness $TH has no launch operation ($HARNESS_DRIVER)"; exit 5; }
  OUT=$($HARNESS_DRIVER/launch "$@")
  ...
  (( RC == 0 )) && print -r -- ${first%% *} >> $D/admiral-delegated
```

- **Condition:** inside a ship (admiral driver selected), `--read-only`, harness `codex` or `copilot`. Autopilot doesn't matter.
- **Effect:** handed to `drivers/codex/launch` (`codex exec -s read-only --ignore-rules`) or `drivers/copilot/launch` (`copilot -p` with the read-only tool list), id recorded in `<team-dir>/admiral-delegated`. Admiral never sees it. It gets `LIVE_MESSAGING=0` handling (`SKILL.md:43`, `SKILL.md:122`).
- The reasons the docs give: Codex interactive has no `--ignore-rules`, so a boat would obey the user's git allow rules outside the sandbox (`references/harness-codex.md:167`); a read-only Copilot boat "can't write its report without a permission prompt" (`references/harness-copilot.md:128`). skills#253's resolution answers both by having the admiral driver read the report from the transcript, but that is not built.

## 6. `--member` refused on a hidden teammate

[`agent-teammates/scripts/launch-teammate.sh:59-64`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/launch-teammate.sh#L59-L64):

```zsh
if [[ -n $MEMBER ]]; then
  MEMBER_WHY=
  [[ -z $ADMIRAL_SHIP ]] && MEMBER_WHY="there is no Admiral ship (ADMIRAL_SHIP is unset)"
  [[ -z $MEMBER_WHY && $DRIVER != */drivers/admiral ]] && MEMBER_WHY="a $TH teammate under ADMIRAL_AUTOPILOT=1 runs on its own driver, not an Admiral crew boat"
  [[ -z $MEMBER_WHY && $RO == 1 && $TH != claude ]] && MEMBER_WHY="a read-only $TH teammate runs headless on its own driver, not an Admiral crew boat"
  [[ -n $MEMBER_WHY ]] && { echo "--member needs a launch through admiral crew launch, and $MEMBER_WHY; put $MEMBER's instructions in the prompt file and launch $NAME with --role instead"; exit 5; }
```

- **Condition:** `--member` and any of: no ship; the driver isn't the admiral one (Codex/Copilot under autopilot, from refusal 4); `--read-only` on Codex/Copilot (refusal 5). The admiral driver repeats the read-only check at `drivers/admiral/launch:11`.
- **Effect:** this one stops and says why (exit 5), before any launch. But its advice is to relaunch with `--role` and paste the member's instructions into the prompt, so the teammate that then runs is hidden and loads none of the member's skills. `SKILL.md:98` documents the same.

## 7. Commodore rules out teammates that read others' text before an unattended Copilot run

[`commodore/references/harness-copilot.md:65`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/commodore/references/harness-copilot.md#L65):

> Before an unattended run on Copilot, tell the engineer in the decision batch that until Copilot's OS sandbox (#49) lands, any teammate that reads text from people other than the engineer is unsafe: read-only teammates can write any path, and writers run as the engineer. That rules out the review mission (someone else's PR) and the PR-feedback mission's triager and fix units on comments from untrusted people. Record the answer in `state.md`. In autopilot mode this is a high-stakes call. Agent-teammates' "Security caveats" has the detail.

- **Condition:** a Commodore run whose `HARNESS` is `copilot`, about to run unattended. Not tied to Admiral or to the platform.
- **Effect:** the coordinator asks in the decision batch, and the review mission and untrusted PR-feedback units are ruled out unless the engineer accepts; the answer lives in the run's `state.md`, not per fleet. Under autopilot, `commodore/SKILL.md:49` defines a high-stakes call as one that autopilot "puts in a question item and stops the run". So it doesn't hide anything; it stops and asks, every run.

## Copilot's shell tool on Windows

Still `bash` on every platform. Nothing in `agent-teammates` mentions `powershell` or Windows (`grep -ri 'powershell\|windows'` over `skills/engineering/agent-teammates` finds nothing).

- [`drivers/copilot/lib.zsh:32`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/drivers/copilot/lib.zsh#L32) (read-only): `CP_FLAGS+=(--available-tools bash view glob grep --deny-tool=write --allow-tool`
- [`drivers/copilot/lib.zsh:36`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/drivers/copilot/lib.zsh#L36) (writer): `CP_FLAGS+=(--available-tools bash view edit create glob grep --allow-all-tools --deny-tool`
- [`drivers/admiral/launch:56`](https://github.com/jbuffin/skills/blob/1cfe42f954c0893a3584c541779f5a99d33e70d8/skills/engineering/agent-teammates/scripts/drivers/admiral/launch#L56) (crew boat): `RAW=(--no-ask-user --allow-all-tools --available-tools bash view edit create glob grep`

The fix is recorded, not applied: [skills#93 comment](https://github.com/jbuffin/skills/issues/93#issuecomment-7400908268) (2026-12-04, Windows 11 arm64, Copilot CLI 1.0.120) found that `bash` doesn't exist on Windows, so every Copilot teammate there gets only `view`, `grep` and `glob` ("Tool 'bash' does not exist"); with `powershell` the existing `shell(git log)` allow rule matches, and Copilot's own parser refuses `git log --output=<file>` in a read-only teammate. Its conclusion: "pick the shell tool by platform: `bash` on the Mac, `powershell` on Windows." skills#253 assigns that spelling to [skills#252](https://github.com/jbuffin/skills/issues/252), which is open.

## What skills#253 decided (and what P4 still has to build)

From the [resolution comment](https://github.com/jbuffin/skills/issues/253) on skills#253 (closed COMPLETED 2026-12-03, no linked PR or commit):

- Inside a ship, every teammate is a crew boat on every platform; the headless exception for read-only Codex and Copilot teammates goes away on the Mac too (removes refusal 5 and the read-only branch of 6).
- A read-only boat launches with its harness's read-only flags through `--arg`; the admiral driver reads the turn's final message from the transcript (`crew list --json` gives the path) and writes the report and `.done`. `admiral crew launch` needs no read-only option.
- Read-only boats stay open and re-taskable, so `LIVE_MESSAGING=1` for every teammate in a ship; the per-teammate variant lines and `admiral-delegated` go away.
- Autopilot: waits on [admiral#1152](https://github.com/jbuffin/admiral/issues/1152). Until then the admiral driver's `available` refuses Codex/Copilot in an autopilot ship on Windows with a reason, and the Mac keeps the own-driver path (refusal 4 stays on the Mac until #1152).
- The `powershell` tool name belongs to skills#252.

None of this is on main at `1cfe42f`. Refusal 7 is outside skills#253's scope entirely.
