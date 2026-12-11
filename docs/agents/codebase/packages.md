# Package map

The Go packages and what each owns, and the top-level directories. Read it to find the package for a change.

- `cmd/admiral/`, `internal/`: the Go server and CLI.
  - `internal/auth` is access control (per-device tokens in `$ADMIRAL_HOME/devices.json`, pairing codes, the device API; see [devices](devices.md)).
  - `internal/server` is HTTP and WebSocket.
  - `internal/home` finds `$ADMIRAL_HOME`.
  - `internal/fsnotify` is an in-repo copy of fsnotify v1.9.0 with a kqueue remove-before-close fix; drop it once upstream releases the fix.
  - `internal/station` is this Mac's station: its fixed ID, kept in `$ADMIRAL_HOME/station.json`, and short name. The default name is computed on each start and never written there; only a `name` already in the file wins over it. A damaged file stops start-up, because a new ID would orphan paired stations. A `-tags e2e` build takes the computer name from `ADMIRAL_COMPUTER_NAME_TEST` instead of the Mac.
  - `internal/crew` resolves crew members and their notes from layer directories it is handed (read-only; it reads no environment variable).
  - `internal/pathid` answers "same place" and "inside" for paths: `Resolve` follows links (on Windows through the open handle's final path), keeps what does not exist yet below its deepest existing parent, and returns an error rather than a spelling when it cannot resolve.
  - `internal/launcher` resolves a launch's pinned members over the built-in (the installed Commodore's `crew/`, found by `skillindex.CommodoreDir`), fleet and repo layers.
  - `skillindex.List(harness, env, dir)` with an empty `dir` reads no project skills and no project plugin settings, so `""` asks for user and plugin skills only.
  - `internal/launchorders` lists the members a launch could pin.
  - `internal/crewapi` serves a fleet's Crew page (`/api/fleets/<key>/crew`), drafts a new member from a description with one judge call (`draft.go`, prompt `crewwriter.md`; the call is the `Service.Judge` seam, `judge.Run` when nil).
  - `internal/crewapi` also holds the write side of the crew directory: fleet member files and notes, written atomically through `Lstat`-checked paths that refuse a link (`ApplyNotes`, `KeepAdHoc` and `DropAdHoc` are what `internal/inbox` calls to write kept crew notes and ad hoc members, all under one `writeMu` hold and all-or-nothing: they plan every write in memory, refuse a misfit before writing, and put back what they wrote if a later write fails; `AppendNote` adds one note; they make the crew directories themselves).
  - `internal/config` loads, validates, watches and writes `$ADMIRAL_HOME/config.json`; it also reads and writes the top-level `max_ships` and `campaign_max_ships` (see [launching ships](launch.md)).
  - `internal/sessionhost` is the only non-test package that runs tmux or builds its commands (`TestNoTmuxOutsideSessionhost` guards it: callers use its `Ops` and `SessionHost`) and holds the one tmux control-mode connection on `$ADMIRAL_HOME/tmux.sock` (it re-reads the sessions about every half second, and a global `alert-bell` hook stamps bells through one `$ADMIRAL_HOME/harness/bell.sh` that takes the socket as its first argument). The next two bullets cover the Fleet tmux servers.
  - `Set` (`set.go`) adds one member per Fleet tmux server under `$ADMIRAL_HOME/tmux/` (`FleetSocket`, `EnsureTmuxDir` in `socket.go`; ADR 0070): it joins the ones that answer at `Run` with `tmux -N`, keeps a dropped one lost, and marks it gone, with a `Gone` event, when a probe finds nothing listening; only `Set.Ensure` starts a server. The station Host is still run by its caller.
  - `Servers` (`servers.go`) is the one view over the station and every member: `Set` implements it, `StationOnly(host)` wraps a Host alone, and `ReadHome` reads every socket of a home with no server started. Ships, chat, shipconv, the bridge and the CLI read through it and write to the socket on the row; global list gates wait on its `Ready` and the station's `Known`, never on `Set.Known`.
  - `internal/childproc` starts a child process so that everything it starts can be ended with it (a process group on Unix, a job object on Windows); a cmd prepared by `New` starts only through its `Tree` (`Start` or `Run`).
  - `internal/launcher` creates ships (names, hook bundle in `$ADMIRAL_HOME/harness/`, command lines).
  - `internal/chat` is the AdmiralBot chat session (see [chat](chat.md)).
  - `internal/usage` parses the exit figures a harness leaves (tokens by disjoint class, money with its basis, Codex quota windows) from a Claude, Codex or Copilot transcript, and subtracts cumulative readings, and builds a `usage` outcome record's fields (`ExitFields`: a ship's totals are its own figures plus its crew boats', money only within one basis).
  - `internal/ships` writes the `usage` outcome record beside `ended` at each exit, once per exit and off the pass goroutine (`UsageRead`, filled by `TranscriptUsage`, reads the ship's and its crew boats' transcripts; `LastLive` is `usage.Store.LastLive`, see `internal/usage` above).
  - `internal/chat` writes a `usage` outcome record at each reset.
- There is no shared atomic-write helper: each package writes a temp file in the target's directory and renames it (for example `internal/campaigns/follow/store.go`). `internal/crewapi` (`writeAtomic`, `files.go`) and `internal/launcher` (`writeFileAtomic`, `restricted.go`) keep private ones.
- `internal/stackmerge` answers whether a stack's top PR merges into its base, in an Admiral-owned bare clone under `$ADMIRAL_HOME/stackcheck/` (the moored poll's `Service.StackChecker`; see the `stack_ready` paragraph).
- If the tmux host never becomes readable (`sessionhost.SessionHost.Known` stays false), no routine fires, and a ship that ended in the meantime is not marked failed.
- `internal/shiptitle` titles a ship launched without an order (`titled` unset): `shipconv.Tails` keeps each followed transcript's first prompt and Claude Code's `ai-title` (`Tails.Seed`), and once a first prompt is read the titler writes the `title`, `link` and `titled` session options once, from the GitHub title of the main link (`github.Client.ItemTitle`), Claude's title, the titler judge call (`titler.md`, Lookout model) or the first line. A launch from an order or a later round sets `titled` itself. `Service.Titling` is the ship's `titling` field while it works.
- `packaging/`: the Homebrew formula, the curl install script and the notices generator. `make release` builds the tarball.
- `e2e/`: server tests that run the real binary.
