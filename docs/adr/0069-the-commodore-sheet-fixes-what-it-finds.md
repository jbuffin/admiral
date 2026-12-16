# 69. The Commodore sheet and AdmiralBot fix what they find

Status: accepted, amends [ADR 0040](0040-admiral-installs-commodore-as-a-harness-plugin.md) and [ADR 0023](0023-admiralbot-is-a-coordinator-fenced-to-an-admiral-mcp-server.md)

## Context

The Commodore badge could Install and Update, but a **Loose copy** only got advice to delete folders and then press Install, with no steps, command or button. The sheet listed every dock on its own, so one problem repeated once per fleet and harness. The engineer wants AdmiralBot to be able to fix its fleet's Commodore, the sheet grouped by fleet with only the issues in it, and every issue correctable from the sheet.

## Decision

**Admiral fixes a fleet's Commodore itself, through one fleet-fenced server route, and the engineer or that fleet's AdmiralBot starts it.**

### The route

- `POST /api/fleets/<fleet>/commodore/fix` starts a fix on each of the fleet's docks that needs one, or on the one harness named. `missing` is installed and `outdated` or `update-available` is updated with the commands ADR 0040 already runs. A loose copy is switched to the harness plugin. A dock whose executable is not on this machine is skipped.
- The fix runs in the background and the route answers at once, because a run can take longer than a harness waits for a tool call. Each dock's last fix is held in memory and shown by both status routes.
- It holds the same lock per harness and configuration directory as Install and Update until the fix ends.
- A **loose copy** is its own fact, not the `unknown-version` state: a harness plugin whose manifest has no version is also `unknown-version`, and Admiral doesn't touch it.
- `GET /api/fleets/<fleet>/commodore` reads one fleet's docks.

### AdmiralBot

- Two MCP tools, `fix_commodore` and `commodore_status`, call those routes for the chat's own fleet. AdmiralBot still has no file or shell tools.
- It fixes only on the engineer's current instruction, typed or sent from the sheet, never on a commitment or a routine. The server refuses the call in a report, digest or scout turn; the rest stays with the prompt, as in ADR 0023. Routines and ships can't. The fix record names who started it.

### Switching a loose copy to the harness plugin

1. Install the harness plugin. This is harmless while the loose copy still wins. If it fails, nothing is moved.
2. Read the package's skill names from the installed harness plugin. If they can't be read, nothing is moved.
3. In the dock's loose skill folders, collect only the entries named after a package skill. The engineer's own skills, and the crew members, stay.
4. Move them into `$ADMIRAL_HOME/commodore-backup/<fleet>-<harness>/<UTC time>/`. Nothing is deleted, and a link moves as a link. A failed move puts back what was moved.
5. Check the dock again. If a loose copy still wins, everything is put back. If the harness plugin is old, update it once.

The result names the backup and the commands that undo the switch. A harness command shown for the engineer to run carries the dock's configuration-directory variable when the dock's `env` sets one, because their terminal doesn't.

Admiral never moves a copy from a folder another fleet also reads (Codex and Copilot both read `~/.agents/skills`, which corrects ADR 0040's note that only Codex does). Folders are compared by resolved path, and another fleet also reads a folder when a link in one of its skill folders resolves to it or under it. That switch fails and shows the commands to run by hand.

### The sheet

- One section per fleet that has an issue, one row per dock with an issue, and each kind of issue explained once per fleet.
- Each dock keeps its own button, **Install**, **Update** or **Switch to plugin**.
- **Ask AdmiralBot to fix** shows the message it will send, then sends it to that fleet's chat. It never starts the chat.

## Considered options

- **A server route behind an MCP tool** (chosen). The fix stays code that is tested, and AdmiralBot's fence doesn't widen.
- **Let AdmiralBot launch a ship to fix it.** A ship has a shell, but the fix would depend on a model reading folders correctly, and a ship is a heavy way to run four commands.
- **Give AdmiralBot a shell for this.** It breaks the fence ADR 0023 rests on.
- **Delete the loose skill folders.** It is simpler, but the engineer may have edited them.
- **Move only `commodore`.** The rest of the package would stay loose and keep winning over the harness plugin's skills of the same names.

## Consequences

- The package's skill names come from the installed harness plugin, so a skill the package has since dropped stays loose.
- A switch of one dock can move folders in `~/.agents/skills` that a link in another dock of the same fleet points to. That dock then reads as `missing`, and **Install** fixes it.
- AdmiralBot's install or update can reach a configuration directory another fleet shares. This is accepted: it is the same package, and the engineer can already do it from the sheet.
- A fix's record is lost on restart. The dock's state is read from disk, so nothing else is.
