# 13. Each harness starts with the prompt on its command line

Status: accepted, amended by [ADR 0026](0026-untrusted-work-runs-on-a-restricted-ship.md) (outside text for a worker-launched ship goes in `.admiral/untrusted/event.md`, never on the command line) and [ADR 0030](0030-ship-conversations-come-from-a-first-party-adapter-per-harness.md) (`--session-id` for Claude Code and Copilot, `--ui-server` for Copilot, and a wrapper with Admiral's own `--remote` for Codex); amended 2026-12-22 below: Codex ships skip the update prompt and trust their own worktree

## Context

Admiral starts each ship's harness itself (ADR 0003) as an argument list, with no shell, from the fleet's executable, `args` and `env` (ADR 0010), in the checkout picked in launch orders (ADR 0009). Launch orders picks Commodore, a used skill, a custom skill or no skill ("Just launch"), and the order is freeform text. ADR 0007 adds Admiral's needs-you hooks to every launch. Commodore Launcher verified that all three harnesses submit a prompt given at launch and run a skill named in it. A probe against Claude Code 2.1.302, Codex CLI 0.162.1 and Copilot CLI 1.0.98 checked how each one parses that prompt, stores folder trust and keys Codex's hook trust ([Launch command line per harness](https://github.com/jbuffin/admiral/issues/37)).

## Decision

**The command line** is the fleet's executable, the fleet's `args`, Admiral's flags, then the prompt:

```sh
claude  <args> --settings ~/.admiral/harness/claude-settings.json -- '<prompt>'
codex   <args> -c 'hooks.<Event>=[…]' … -c 'tui.notification_method="bel"' -- '<prompt>'
copilot <args> --plugin-dir ~/.admiral/harness/copilot --interactive='<prompt>'
```

`--` lets a prompt start with `-` on Claude Code and Codex, and Copilot only takes such a prompt in the `--interactive=` form.

**The prompt** is `/<skill> <order text>` on Claude Code and Copilot and `$<skill> <order text>` on Codex, for Commodore, used skills and custom skills alike. The order text is one argument, newlines kept, with only leading and trailing whitespace trimmed. "Just launch" sends the order text exactly as written. Just launch can also take optional text typed in launch orders; it goes first, trimmed, then a blank line and the order text as written.

**A custom skill name** is used as typed, except that one leading `/` or `$` is stripped. A name containing whitespace is refused in the field ("Skill names have no spaces").

**Every hook is `tmux set -p @admiral-state <state>`.** tmux finds Admiral's socket and the pane from `$TMUX` and `$TMUX_PANE`, so the command names no ship, socket or install path, and the Codex hook definitions stay identical across ships, fleets and upgrades. Admiral appends the directory of the tmux it uses to the end of each ship's `PATH`.

**The bundle lives in `~/.admiral/harness/`:** Claude Code's settings file and Copilot's plugin folder. Admiral rewrites them at every start and all fleets share them. Codex's hooks need no file.

**Admiral skips no harness dialog**, except the two for Codex ships in the 2026-12-22 amendment below.

- Codex hooks are trusted through Codex's own review dialog, once per fleet, as in ADR 0007. Admiral never passes `hooks.state`, although a per-launch `-c 'hooks.state={…}'` with Codex's hash would skip the dialog.
- Search roots are not pre-trusted. Each harness asks for folder trust the first time it runs in a checkout, and the engineer answers on the bridge.

The no-first-hook rule (ADR 0007) shows a ship stopped on any of these dialogs as needs-you.

## Considered options

- **Pre-trusting search roots.** It would save one dialog per checkout per fleet, but the harnesses differ. Claude Code has no per-launch skip, so Admiral would write `hasTrustDialogAccepted` into the fleet's `.claude.json`, inside the identity directory Admiral never touches (ADR 0010). Copilot only skips it with `COPILOT_ALLOW_ALL=true`, which also approves every tool. Only Codex has a clean per-launch override (`-c 'projects={…}'`).
- **Pre-trusting Codex hooks with `hooks.state`.** It works for one launch and writes nothing, but it forges the input of a safety check from an undocumented hash format read in Codex's source.
- **Guarding "Just launch" text.** Text starting with `/` runs a slash command on Claude Code and Copilot, and on Claude Code a prompt that is exactly a subcommand name (`doctor`, `update`) runs that subcommand even after `--`. A leading space would prevent both, but "Just launch" promises the text unchanged.
- **Hooks that call the Admiral binary.** A Homebrew upgrade changes its path, which would change the hook definitions and bring back Codex's review dialog in every fleet.

## Consequences

- An order whose whole text is a Claude Code subcommand name, launched with "Just launch" on Claude Code, runs that subcommand. Accepted.
- On Codex, a fleet's own `-c hooks.<Event>=…` for an event Admiral hooks is replaced by Admiral's, because the last `-c` wins. Repeated `--settings` and `--plugin-dir` combine with the fleet's own.
- The first launch in each checkout stops on folder trust, on every harness and in every fleet, except a Codex ship in its own worktree. Behind `codex-pane`, Codex 0.178.0 doesn't stop: it starts with the folder's `.codex/` disabled and shows a warning.
- A hook bundle change that alters a Codex hook definition brings back the review dialog once per fleet.

Amended 2026-10-18 ([#5](https://github.com/jbuffin/admiral/issues/5)): every hook now runs `admiral hook <event>` through a fixed `~/.admiral/bin` on `PATH`, so the hook text stays the same across upgrades (ADR 0014). A live check showed that a bare `tmux set -p` writes to the session's active pane, not to `$TMUX_PANE`, so hooks pass `-t "$TMUX_PANE"`. This went unseen while every ship had a single pane.

Amended 2026-10-20 ([#102](https://github.com/jbuffin/admiral/issues/102)): tapping a dock with no order selected opens launch orders without an order, which offers no skill, only a text box and the directory. The text is sent as the prompt as one argument, newlines kept and leading and trailing whitespace trimmed, with no guard, so text starting with `/` or `$` runs that skill or command. When the text is empty, the command line ends after Admiral's flags: no `--` and no prompt, and the harness starts idle. The no-first-hook rule (ADR 0007) shows that ship as needs-you.

Amended 2026-11-24: that empty-text ship has run `SessionStart`, so it shows as needs-you `idle`, not `not_started` (ADR 0007, ADR 0015), and keeps the message box.

Amended 2026-12-09 ([ADR 0067](0067-a-ships-pane-cannot-reach-the-session-hosts-tmux-server-by-accident.md)): hooks no longer find the socket and pane through `$TMUX` and `$TMUX_PANE`; they read `ADMIRAL_TMUX_SOCKET` and `ADMIRAL_PANE`, falling back to the two for a ship launched before.

Amended 2026-12-22 ([#1277](https://github.com/jbuffin/admiral/issues/1277)): Codex's "Update available" prompt takes a ship's first Enter, and so does its folder-trust prompt where Codex runs without its app-server (on Windows, and when `codex-pane` falls back). So a Codex ship gets `-c check_for_update_on_startup=false` and, when it runs in a worktree Admiral made for it, `-c 'projects={"<worktree>"={trust_level="trusted"}}'`. Both last for that run only and Admiral writes neither to Codex's config. No other folder is trusted: a scout, a ship in the checkout and event and promoted ships' clones are not. A fleet or launch whose args set either key keeps its own value, and Admiral leaves that key out. Crew boats, AdmiralBot's chat and hook review are unchanged.

Trust is more than skipping a prompt: it lets the repository's own `.codex/config.toml` load, and that file can turn off approvals and the sandbox and start MCP servers. So Admiral leaves the key out in two cases. First, when the engineer's Codex config (`config.toml` in the `CODEX_HOME` the ship runs with, and the file of a selected `--profile`) has an entry for the worktree or the main repository root that isn't `trusted`: their `untrusted` wins. A config Admiral can't read or parse counts the same. Admiral only reads these files. Second, on a relaunch, wake or resume into a kept worktree, when anything under `.codex/` differs from the commit the worktree was cut from, uncommitted, untracked and ignored files and symlinks included, or when that can't be told, as for a worktree made before Admiral recorded the commit. Admiral therefore doesn't trust a worktree whose `.codex/` a ship or its checked-out branch changed; an entry of the engineer's that trusts the repository still applies. Admiral doesn't read Codex's system or managed config, and doesn't follow what a `.codex/` setting runs from elsewhere in the repository.
