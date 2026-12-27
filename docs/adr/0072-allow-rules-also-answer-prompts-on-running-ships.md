# 72. Allow rules also answer prompts on running ships, and a preflight can propose them

Status: accepted, amends [ADR 0046](0046-allow-rules-are-admirals-added-to-ships-at-launch.md), amended by [ADR 0084](0084-copilot-runs-no-ui-server-on-windows.md): a Copilot ship on Windows can't be answered while it runs.

## Context

ADR 0046 adds allow rules to a ship only when it launches. A Commodore run's preflight drafts the rules its run needs while the coordinator ship is already running, so a rule the engineer adds then never reaches the coordinator. In one Copilot run ([jbuffin/skills#114](https://github.com/jbuffin/skills/issues/114)), the engineer answered 36 prompts by hand, and 25 of them were the coordinator's own skill-script calls. Separately, the only way a rule got proposed was from a prompt a person had already allowed by hand, so a run had to be blocked once before it could be helped. [Grilling: how does a preflight hand Admiral allow rules before a run?](https://github.com/jbuffin/admiral/issues/1375) settled both.

## Decision

**An allow rule also answers a matching prompt on a ship that is already running, and a preflight can propose rules before any prompt.**

- **Live answering.** Every allow rule is still added at launch. When a ship's harness prompts anyway, Admiral answers the prompt if a rule for that ship's harness, fleet and repo matches it: Copilot through `session.permissions.handlePendingPermissionRequest`, Claude through the `PermissionRequest` hook's allow decision, and Codex through the app-server's `requestApproval`. The permission log records the answer as answered by `rule`, naming the rule, and such answers never feed a new proposal.
- **Preflight proposals.** A ship proposes rules with `admiral allow-rules propose`, in a shape that isn't tied to any harness: a command prefix, a url host or a write path, each with one reason line. Admiral writes each harness's own format. The proposals go to one Inbox item per proposing ship, with Add or Skip on each rule. A rule that no prompt produced passes the never list plus a shape check: an exact prefix, a literal absolute script path, no shell metacharacters or variables, and no bare interpreter. Restricted ships and event ships can't propose.
- **Approval stays in Admiral.** Only Add in Admiral's Inbox adds a rule. An answer given inside the session doesn't count, because Admiral can't tell it from the agent's own.

## Considered options

- **Rules answer running ships too** (chosen). The rule the engineer just added takes effect on the session that needs it, including the coordinator.
- **Launch-time only, as in ADR 0046.** Simpler, but the coordinator keeps prompting until it relaunches, and that was most of the cost in the run above.
- **Preflight writes each harness's settings itself.** That's what happens today on Claude. It breaks ADR 0046's rule that Admiral is the only writer, and Copilot never reads Claude's format.

## Consequences

- Admiral now answers permission prompts on its own, but only ones covered by a rule the engineer added. The never list, and Add being the only way to keep a rule, bound what it can allow.
- A Codex crew boat that isn't behind the app-server can't be answered live. It sees only `rules/admiral.rules`, and Codex reads that file once, when a thread starts ([Research: does a running Codex session pick up a changed rules file?](https://github.com/jbuffin/admiral/issues/1427)). A rule added mid-run reaches such a boat only at its next launch, and its card says so.
- Removing a rule doesn't take it away from a Codex thread that's already running, since that thread keeps the rules it started with. The fleet's Undo has to say so.
- A run doesn't wait for the engineer to answer the proposal. The preflight's all-clear has to name the rules still pending.
