# Fake harness servers

The fake Copilot's `--ui-server` and the fake Codex's app-server. Read this before writing a test that reads either harness's argv or needs its live observer. The rest of the fake harness is in [`fakes.md`](fakes.md).

A Copilot ship or crew boat on the fake always launches with `--ui-server --port <n>`: the fake exits 0 for `--ui-server --port <n> --version`, Admiral's support check.

- The check cannot be switched per test: Admiral runs it in its own process, without the dock's env, on the resolved `fake.sh`.
- By default nothing listens on that port. A dock env `FAKE_UI_SERVER=protocol` makes the pane's fake serve it (`e2e/fakeharness/uiserver.py`, on 127.0.0.1), listening before the first cue, for a test that needs the live observer.
- It answers `connect`, `session.resume` and `session.detach` and pushes no `session.event`. In the pane's recording directory it writes `ui-server-listening` once it listens and its own output to `ui-server.log` (read it when nothing attaches), and appends each request to `ui-server-calls`, one line each: the method, then for `session.resume` a space and the session id (`boatUIServerCalls` in `web/e2e/shell.ts`).

A Codex ship's or crew boat's pane runs `admiral codex-pane`, which starts the fake `codex` as `app-server --listen unix://<path>` first.

- The fake answers `codex --help` (the wrapper's `--no-daemon` probe) with a line listing `--no-daemon`, unrecorded, and exits 1 at once for that (it records nothing and runs no cues), so the wrapper falls back and the recorded argv may start with `--no-daemon` (`record.codexTUIArgv` strips it).
- In `internal/codexpane` the fake lists `--no-daemon` in `--help` only with `FAKE_NO_DAEMON=1` and rejects it otherwise, as an old Codex does; `expectPlain` takes whether it was advertised.
- A fleet env `FAKE_APP_SERVER=listen` makes it listen on the socket instead (python3, which the test warms first), and the recorded argv then starts with `--remote unix:///tmp/admiral-<uid>/<hash>.sock`: `TestCodexShipRunsOnItsOwnAppServer` is the one journey on that path.
- `FAKE_APP_SERVER=protocol` (`e2e/fakeharness/appserver.py`) speaks the app-server protocol, for a test that needs the live observer: one loaded thread, `0199c0de-0000-7000-8000-000000000001`, which the test names its rollout after (`FAKE_CODEX_THREAD` in `web/e2e/shell.ts`).
- It hands off through files in the pane's recording directory (a boat's is `rec/<ship>/crew/<boat>/`): it appends a line to `app-server-resumed` for each `thread/resume` it answers; when the test writes `ask.json` (a `questions` array, renamed into place) it asks it as `item/tool/requestUserInput`; once it has asked and the TUI has recorded `stdin` it sends `serverRequest/resolved` and writes `app-server-resolved`. It records nothing else.
- Its socket is in `/tmp/codex-daemon-<uid>/` (`admiral-fake-<hash>`, removed on exit), outside `ADMIRAL_HOME`. That is the one exception to host isolation here: Admiral dials only a socket directly in Codex's daemon directory, which nothing overrides at runtime.
- The wrapper itself is tested in `internal/codexpane` with a fake exe passed by path; launcher tests that read the harness's argv install a pass-through stand-in for the wrapper (`installPassThroughWrapper`).
