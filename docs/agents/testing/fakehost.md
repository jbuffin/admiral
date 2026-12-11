# The in-memory session host

A test that needs a session host and no tmux uses `fakehost.New()` (`internal/sessionhost/fakehost`), an in-memory `SessionHost` that runs no program.

- Run it as any host and wait on `Ready`. `Exit`, `Signal`, `Bell` and `Hook` stand in for what a pane's program and hooks would do, `Lose` and `Restore` for a lost server, and `MissingPane` names a pane that does not exist. `Join` fails, because there is no terminal.
- It publishes inside the writing call, without yielding, so a subscriber that has to keep up must read as the writes go (read each write's event before the next burst), or it gets `Lagged`.
- `conformance.RunModel` (`internal/sessionhost/conformance`) holds it to the same cases as the tmux host; every `Subject` gives `Missing`, and one whose panes run no program also gives `End` and `NoProgram`. The fake refuses a write with `sessionhost.CheckOptions` and `CheckPaneBatches`, so its limits are tmux's.
