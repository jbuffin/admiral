# 63. Claude ships on Windows run bash only, and the guard reads only bash

Status: accepted, amended by [ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md) (the autopilot, crew-boat and scout gates also pass on a fleet's accepted risks, and hooks that deny Codex or Copilot calls have constraints)

## Context

The guard, the never list and allow rule matching parse bash (`internal/cli/guard_shell.go`, `internal/allowrules/`). On native Windows, Claude Code has a PowerShell tool on by default beside Bash, and Codex and Copilot always run tool calls in PowerShell ([#873](https://github.com/jbuffin/admiral/issues/873)). Autopilot depends on the guard, and restricted ships depend on a sandbox Claude Code doesn't have on native Windows. [#878](https://github.com/jbuffin/admiral/issues/878) decided whether Admiral learns PowerShell or holds Windows ships to bash, and a probe on the arm64 VM ([#933](https://github.com/jbuffin/admiral/issues/933)) confirmed the pin works.

## Decision

**Every Claude ship and crew boat on Windows is pinned to the Bash tool in Git Bash. The guard stays a bash guard, and nothing in Admiral parses PowerShell.**

- **The pin.** Every Claude launch on Windows, by hand or in autopilot, sets `CLAUDE_CODE_USE_POWERSHELL_TOOL=0` in the launch's `--settings` env, and Admiral sets `CLAUDE_CODE_GIT_BASH_PATH`. Claude then registers only Bash, so allow rules, transcripts and the guard all see one shell.
- **Git for Windows is required.** `admiral setup` and `admiral doctor` check for `bash.exe` and refuse a Windows Claude fleet without it, pointing to `winget install Git.Git`.
- **A fail-closed backstop.** The guard's matcher also names `PowerShell`, and in autopilot it refuses every PowerShell call (`powershell_tool`) in case the pin breaks.
- **No way into another shell.** Under Git Bash, autopilot refuses `cmd //c`, `powershell` or `pwsh` with a script or file, `wsl`, `start`, and running a `.bat`, `.cmd` or `.ps1` file, as `shell_script`. Program names fold the way Windows runs them (`GH.EXE` and `C:\…\gh.exe` count as `gh`).
- **Autopilot runs on Claude, or on a harness whose risks the fleet accepted on this platform.** Codex and Copilot have no guard on Windows, as on the Mac, so an accepted fleet runs them unguarded. _Amended by [ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md): this replaces "Autopilot stays Claude-only on every platform." See [which gates it passes](0074-a-fleet-can-accept-the-risks-of-a-harness.md#which-gates-it-passes)._
- **Any future Codex or Copilot hook that denies a call** must deny with the harness's own JSON, never by exit code; must never crash; and must answer well within 30 seconds. On Windows Codex turns exit 2 into exit 1 and runs the call, and Copilot on either platform ends a hook after 30 seconds and runs the call ([#1221](https://github.com/jbuffin/admiral/issues/1221), [#1219](https://github.com/jbuffin/admiral/issues/1219)). If a guard is ever wired into Copilot, a hung guard becomes a risk on both platforms. _Added by [ADR 0074](0074-a-fleet-can-accept-the-risks-of-a-harness.md)._
- **Allow rule proposals use only the harnesses' word forms**: Copilot's `shell(<identifier>)` and Codex's `proposedExecpolicyAmendment`, which holds the inner command's words. A form that isn't a plain word list is dropped with a reason.
- **The never list gains Windows entries on every platform**: PowerShell cmdlets and their default aliases (`Remove-Item`, `del`, `ri`, `Invoke-WebRequest`, `iwr`, `curl` and `wget` as 5.1 aliases, `Invoke-Expression`, `iex`, `Start-Process`, `Set-Content`, `Set-ExecutionPolicy` and others) and Windows programs (`cmd`, `wsl`, `certutil`, `bitsadmin`, `reg`, `schtasks`, `icacls`, `robocopy`, `winget`, `cmdkey`, `start`), matched with case folded, `.exe` stripped and either path separator.

## Considered options

- **Pin Claude to bash** (chosen). One shell for the guard, the rules and the transcripts, at the cost of requiring Git for Windows.
- **A PowerShell guard in Go.** Parity for Codex and Copilot autopilot, but a second parser for a language with far more ways to run code, and Admiral would own its gaps.
- **A guard that calls PowerShell's own parser.** Exact parsing, but a PowerShell process per tool call and a guard that trusts the shell it guards.
- **Refuse autopilot and allow rules on Windows.** Nothing new to build, but a large parity gap for the harness that can be held to bash.

## Consequences

- Amends ADR 0026: Claude Code has no sandbox on native Windows, so its restricted profile can't fail closed. Windows fleets take ADR 0026's fallback for a fleet with no capable harness: A3 drops to A1 (propose), and a Draft fix routine shows as reduced to Propose.
- Codex proposes rules only in the inner command's words. If a proposal is ever a `pwsh -Command …` wrapper, the never list refuses `pwsh` and Codex gets no proposal.
- A PowerShell guard, for Codex or Copilot autopilot or for Claude ships with the PowerShell tool, is out of scope until this ADR is revisited.
