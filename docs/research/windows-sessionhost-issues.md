# Which open sessionhost issues does SessionHost over tmux absorb?

Research for [Research: which open sessionhost issues does SessionHost over tmux absorb?](https://github.com/jbuffin/admiral/issues/1192), on the [Windows port spec](https://github.com/jbuffin/admiral/issues/1150) map. Code read at `origin/main` `3955cba3`. Line numbers are from that commit.

## What the slice does

The spec's second first slice, "`SessionHost` over tmux", puts one pane-level `SessionHost` interface in `internal/sessionhost` with tmux as its only implementation. tmux's command strings and the control-mode `Client` go private to the tmux side, the bridge moves to `join`, `ADMIRAL_PANE` is set on every pane and `admiral hook` reads it first (falling back to `TMUX_PANE`), tmux `focus-events` is turned on, and a conformance suite runs against tmux ([spec, "The session host" and "First slices"](https://github.com/jbuffin/admiral/issues/1150); ADR 0062, `docs/adr/0062-windows-ships-run-in-admirals-own-conpty-host.md`). On Windows the hook writes its options to the host over the pipe.

Today `sessionhost.Server` is a concrete struct (`internal/sessionhost/server.go:22`) built with `sessionhost.NewServer(tmux, socket)` in 15 files outside the package: `internal/ships` (5 files), `internal/chat` (2), `internal/bridge` (2), `internal/shipconv` (3), `internal/launcher`, `internal/cli/advise.go`, `internal/cli/crew.go` and `cmd/admiral/main.go`. Every one of those calls changes when the interface lands.

## Summary

| Issue | Live on main? | What the interface does to it | Recommendation |
|---|---|---|---|
| [sessionhost: one way to run tmux, drop the per-caller style modifiers](https://github.com/jbuffin/admiral/issues/301) | Yes | Callers get a `SessionHost`, not a `Server` they can restyle, so the modifiers can't survive as public API | Absorb |
| [sessionhost: stop exporting raw-argv ReadCurrent/WriteCurrent](https://github.com/jbuffin/admiral/issues/302) | Yes | "tmux's command strings go private" is exactly this issue; the hook must write through host operations so Windows can use the pipe | Absorb |
| [sessionhost: SendLiteral needs -- before the text](https://github.com/jbuffin/admiral/issues/303) | No, fixed | Nothing left; the conformance suite can carry the missing test | Close as moot |
| [Hook runs whatever tmux is first on the pane's PATH](https://github.com/jbuffin/admiral/issues/304) | Yes | The hook gets a host handle instead of bare `tmux` argv; the slice already sets `ADMIRAL_PANE` on every pane and can hand over the binary the same way | Absorb |
| [sessionhost: clearer chat option names and StateCall signature](https://github.com/jbuffin/admiral/issues/305) | Yes | `StateCall` returns tmux argv, so it goes private and becomes a typed host write; the option-name pairs are unaffected | Absorb the `StateCall` half, leave the names |
| [Tidy-ups left from the sessionhost move (#300)](https://github.com/jbuffin/admiral/issues/306) | Yes | The hook.go forwards wrap the raw-argv surface the slice removes; the boundary_test indent is untouched | Absorb the hook.go half, leave the indent |
| [Test the ships logic in-process and keep tmux for what needs a real pane](https://github.com/jbuffin/admiral/issues/998) | Yes | The interface is the seam this issue needs a fake behind; the slice doesn't write the in-process tests | Leave, unblocked by the slice |

## Per issue

### One way to run tmux (301)

Still live. `Server` carries `noUTF8`, `keepEnv` and `split` (`server.go:22-37`), and `run` still has the `utf8After` case (`server.go:96-102`), now set by twelve calls in `server.go`, `livepanes.go` and `rollouts.go`. Callers on main pick their own style:

- `WithoutUTF8().StderrErrors()`: `internal/ships/input.go:70`, `internal/chat/service.go:685, 727, 753`, `internal/chat/layout.go:49`.
- `KeepingTMUXEnv().StderrErrors()`: `internal/bridge/bridge.go:241` (only for `WindowSizes`).
- `WithoutUTF8().KeepingTMUXEnv()`: `internal/bridge/setup.go:69` (setup terminal).
- `WithoutUTF8()`: `internal/cli/crew.go:236` (`LoadBuffer` for crew send).

Once callers hold a `SessionHost`, a per-caller tmux style has nowhere to live: the Windows host has no `-u`, no `TMUX` env and no stderr split. The tmux implementation has to pick one way to run tmux, which is the issue's "What to do". The bridge moving to `join` and crew send moving to "paste a message" also remove two of the four style callers. The issue warns this changes behavior on purpose and asks for `make e2e` over chat, bridge, setup terminal and `admiral crew`; the slice's "the Mac behaves as before" bar and its conformance suite cover that.

Recommendation: absorb.

### Raw-argv ReadCurrent/WriteCurrent (302)

Still live. `ReadCurrent(args ...string)` (`internal/sessionhost/current.go:133`), `WriteCurrent(args []string)` (`current.go:147`) and a newer `WriteCurrentWithin(args []string, d)` (`current.go:141`) are exported and take tmux argv. Callers: `internal/cli/hook.go:77, 99`, `internal/cli/statusline.go:55`, `internal/cli/campaigns.go:204`. The argv builders are exported too: `Join`, `SetPaneCall`, `UnsetPaneCall`, `StateCall`, `CrewTranscriptCall`, `CurrentHarnessCall`, `BoatCall`, `PaneOptionCall`, `SessionPanesCall` (`current.go:34-130`).

The spec makes tmux's command strings private and says the hook writes its options to the Windows host over the pipe. Neither is possible while the hook builds tmux argv, so the slice has to replace these with host operations (read the harness, read a pane option, list a session's panes, write a batch of option sets), which is the issue's ask. Note the issue undercounts the callers: `statusline.go` and `campaigns.go` use the same surface.

Recommendation: absorb.

### SendLiteral needs -- (303)

Fixed on main. `SendLiteral` runs `send-keys -t <pane> -l -- <text>` (`internal/sessionhost/server.go:577-579`); the `--` arrived in "Render chat Markdown properly and answer Claude question calls from the chat" (`ff808a08`, #481), after the issue was filed. The issue also asked for a unit test with text starting with `-`; no test in `internal/sessionhost` calls `SendLiteral`. The doc comment is duplicated (`server.go:575-576`).

In the interface, send-literal becomes "send bytes", and on Windows bytes go to the pane with no argv at all, so the flag problem can't come back there. A conformance case that sends text starting with `-` covers both hosts.

Recommendation: close as moot (fixed), and put a leading-dash case in the conformance suite.

### Hook runs whatever tmux is first on PATH (304)

Still live. `ReadCurrent`, `WriteCurrentWithin` and `WriteCurrent` all run `exec.Command("tmux", …)` with no `-S` (`current.go:136, 144, 148`), reaching the server through `$TMUX` as the header comment says (`current.go:12-13`). Every other call uses Admiral's resolved binary and socket (`server.go:96, 103`).

The slice already adds `ADMIRAL_PANE` to every pane, and the hook must reach the host through a handle rather than argv (see 302). The cheapest fix sits in the same change: the launcher sets the resolved tmux binary (and socket) in the pane's environment next to `ADMIRAL_PANE`, and the hook's tmux side uses them. Mac ships started before the change have only `TMUX_PANE`, so the bare-`tmux` path stays as their fallback until they end. ADR 0019 is already amended for `ADMIRAL_PANE` (its 2026-12-03 amendment); the binary the hook uses belongs in that amendment, and the header comment at `current.go:12-13` changes with it.

Recommendation: absorb, with the bare-`tmux` fallback kept for older ships only.

### Chat option names and StateCall signature (305)

Both halves still live. `ChatModelOpt`/`ChatModelOption` and the effort, fleet, harness and build pairs are in `internal/sessionhost/chat.go:11-37`. `StateCall(pane, reason string, ifUnset bool, state string) []string` is at `current.go:81`, called from `internal/cli/hook.go:57, 65`.

`StateCall` returns tmux argv (`set -p -o -q …`), so it can't stay exported once command strings are private; it becomes a typed state write on the host, and the bool in the middle goes with it. The option names are plain string constants used by both hosts (options are key/value on both), so the interface doesn't touch them.

Recommendation: absorb the `StateCall` half; leave the naming half open (it can be done any time, or folded in by whoever touches `chat.go`).

### Tidy-ups from the sessionhost move (306)

Both items still live. The boundary test's extra-indented lines are at `internal/sessionhost/boundary_test.go:29-30`. The hook.go forwards are now `tmuxOut` (`hook.go:99`, 11 call sites in `internal/cli`), `monitorsOption` (`hook.go:366`), `crewHeldOption` (`hook.go:521`) and a local `sep` (`hook.go:570`).

`tmuxOut` wraps `ReadCurrent` and goes when 302 does. The two option aliases and `sep` are just renames; the slice will rewrite most of `hook.go`'s calls anyway, so dropping them there is free. The boundary test (`TestNoTmuxOutsideSessionhost`) stays per the spec, and its indentation is unrelated.

Recommendation: absorb the hook.go half; leave the indent (or fix it in passing).

### Test the ships logic in-process (998)

Still live and open as `ready-for-agent`. `internal/ships` reaches tmux through `s.tmux()`, which returns the concrete `sessionhost.Server` (`internal/ships/input.go:69-70`), so there is nothing to put a fake behind today; the issue's "the session host … seams it already uses (`sessionhost.Server`, …)" isn't a seam yet.

The `SessionHost` interface is that seam. The slice doesn't write the in-process tests and shouldn't grow to cover them. Once it lands, 998 can put a fake `SessionHost` behind `Service` and move the moor, wake, hand and refusal tests off real tmux. The conformance suite then covers the host side, which shrinks what the remaining tmux rigs in `internal/ships` need to prove.

Recommendation: leave open, and mark it blocked by the interface ticket so nobody builds a second seam first.
