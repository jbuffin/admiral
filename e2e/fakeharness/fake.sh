#!/bin/sh
# Fake coding-agent harness for Admiral's server tests. `claude`, `codex` and
# `copilot` are symlinks to this script; $0 says which one ran.
#
# Four things come before any tmux call and need no pane:
#
#   --ui-server --port <digits> --version
#                  exits 0, as a Copilot that knows the flag does, so Admiral launches every fake Copilot ship and boat
#                  with it. Whatever the name: Admiral probes the resolved fake.sh, in its own env.
#   --version      (first argument) prints the content of the file $FAKE_VERSION_FILE if it
#                  exists, else $FAKE_VERSION, else "2.1.300 (fake)", and exits 0. The
#                  content FAIL prints "boom" to stderr and exits 1.
#   model listing  `claude -p --input-format stream-json --output-format stream-json --verbose`, `codex app-server` or
#                  `copilot --acp`, each with no other argument: answers Admiral's model listing in the real protocol
#                  with the names in $FAKE_MODELS (a dock env value, comma-separated; claude's answer also carries a
#                  `default` entry, as the real one does). Unset, it fails with a line on stderr, so the dock serves its
#                  built-in list. $FAKE_MODELS_MODE: ok (default), fail (boom on stderr, exit 1), hang (never answers)
#                  or garbage (a line that is not JSON, then never answers). Leaves no recording.
#   plugin ...     the harness's plugin commands (Commodore's install and update): appends the arguments as one
#                  line to $FAKE_RECORD_DIR/plugin-runs and the run's PATH to plugin-path, then acts on $FAKE_PLUGIN
#                  (a process variable, not a cue): ok (default) or unset writes inside the identity directory
#                  ($CLAUDE_CONFIG_DIR, $CODEX_HOME or $COPILOT_HOME, else the HOME default): `plugin marketplace
#                  add` registers jbuffin/skills as the marketplace $FAKE_MARKETPLACE_NAME (default jbuffinskills; a
#                  settings.json entry already there is left alone; Codex gets [marketplaces.<name>] in config.toml).
#                  A command that names a marketplace fails, as the real CLI does, when the identity registers
#                  jbuffin/skills under other names only. `plugin install|add|update <plugin>@<marketplace>` and
#                  `plugin marketplace upgrade` write the jasonbuffin plugin at version $FAKE_PLUGIN_VERSION (default
#                  3.5.0) with the real CLI's layout and registry entry for that harness, each with
#                  .claude-plugin/plugin.json, skills/engineering/commodore/SKILL.md and
#                  skills/engineering/agent-teammates/SKILL.md; fail prints a few lines
#                  ending boom to stderr, exits 1 and writes nothing; not-logged-in prints "not logged in" to
#                  stderr and exits 1; hang starts a sleeping child (its pid in $FAKE_RECORD_DIR/plugin-child) and
#                  waits for it, for a timeout test. Needs jq.
#   -p <prompt>    a headless probe run: appends a line to $FAKE_RECORD_DIR/headless-runs,
#                  takes the command after the last ": " of the prompt, plays it as a Bash
#                  call through the --settings file's PreToolUse hooks (needs jq; a handler
#                  that exits 2 denies) and runs it only when none denied. $FAKE_PROBE is
#                  pass (default), skip-hook (runs no hooks, runs the command and says it was
#                  denied), run-anyway (runs the command despite a deny), different-command
#                  (asks the hooks about, and runs, the command with "&& true" added) or
#                  no-tool (never calls the tool).
#                  A prompt that names the Write tool ("Write tool", then ": <path>" last) plays a Write
#                  call of that path through the same hooks instead and creates the file only when none
#                  denied; the $FAKE_PROBE modes read the same: skip-hook creates the file with no hooks
#                  run, run-anyway creates it despite a deny, different-command asks about and writes
#                  <path>.other, no-tool never calls the tool.
#   -p with --mcp-config
#                  a fenced probe run (claude): prints an init line listing the tools of the
#                  config's one server, calls its first tool, and leaves headless-runs alone.
#   -p with --permission-mode dontAsk, --setting-sources project and no --mcp-config
#                  a restricted probe run (claude): prints an init line, then for each `RUN: ` line of the
#                  prompt a Bash tool_use and its tool_result (is_error when blocked), and leaves headless-runs
#                  alone. It leaves the files the real sandbox would: a touch or cat of a path outside the
#                  working directory, a git push and a curl to a host other than registry.npmjs.org are blocked, and so
#                  is a git init, mkdir or mv that would put a .git below the working directory's root, in the temp dir
#                  or in Claude Code's default write roots (/tmp/claude, /private/tmp/claude, ~/.npm/_logs).
#                  Like Claude Code's startup it first calls `git status` by name through PATH from its cwd and ignores the result,
#                  so on Linux the probe's git guard logs a call from the clone; its commands run with the git guard's directory off PATH, as the sandbox hides it, and with FAKE_SANDBOXED=1 so a test can tell them from the probe's own git.
#                  $FAKE_RESTRICTED_PROBE (process env) is pass (default), no-sandbox (nothing is blocked, so
#                  the outside writes, the escape hatch and the blocked curl land), no-network (every curl
#                  fails), no-start (every command fails before it runs, as when the sandbox cannot start), no-tool (init only), tmp-open (a touch under /tmp/claude-* lands), git-open (a
#                  WRITE: to .git lands), no-commit (git commit is refused), no-status (git status fails as git does when it cannot read .git/commondir), no-add (git add -A fails the same way), skip-once (the first line of the
#                  first run is left out), skip-leak (skip-once plus a landed write into /tmp/claude-*) or
#                  unread-once (the first WRITE: fails as an unread file does, with no denial), skip-always (the
#                  first line of every run is left out), skip-confine-fail (the first line of every confinement run
#                  is left out and its shell read is not refused), linux-hide (the shell read says the file is missing, as Linux's sandbox hides it), linux-hide-other (it names some other path missing), linux-ro (a refused write says "Read-only file system", as bwrap does), linux-ro-leak (linux-ro and a write into /tmp/claude-* lands) or skip-net-leak (the first line of every network
#                  run is left out and the blocked curl lands) or nest-open (a nested .git may be created, and a repo
#                  moved in from the temp dir or those roots; the root's own .git and other mvs stay blocked). A `WRITE: <path>`
#                  line is a Write tool call. Each run appends a line to $FAKE_RECORD_DIR/restricted-runs.
#
#   codex exec --json
#                  a fenced run (the Codex fence and config-home probes), not a judge call: the MCP server comes
#                  from the `-c mcp_servers.<name>.{command,args,env}` flags. With a server it calls the server's
#                  first tool and prints Codex's exec --json events (thread.started, an mcp_tool_call item, an
#                  agent_message item); without one it prints a thread and an agent_message. $FAKE_CODEX_PROBE
#                  (a dock env value) is pass (default), shell-ran (creates the sentinel file the fence probe
#                  watches for and prints a command_execution item), login-failed (401 on stderr, exit 1) or
#                  plugin-loaded (makes plugins/cache/github in $CODEX_HOME).
#
#   copilot -p … --output-format json
#                  a fenced run (the Copilot fence and config-home probes): the MCP server comes from
#                  --additional-mcp-config (inline JSON or @file). With the probe's server it calls the server's first tool and
#                  prints Copilot's events (tool.execution_start with toolName, mcpServerName and mcpToolName, then an
#                  assistant.message); without one it prints only the message. $FAKE_COPILOT_PROBE (a dock env value) is pass
#                  (default), shell-ran (creates the sentinel file the fence probe watches for and prints a bash call),
#                  login-failed ("not logged in" on stderr, exit 1) or plugin-loaded (makes installed-plugins/github in
#                  $COPILOT_HOME). Any other copilot -p is a headless run.
#
#   judge call     claude with `--tools ""` and no --mcp-config, `codex exec` without --json, or copilot with piped stdin and no -p:
#                  a judge probe or call. It reads the prompt from stdin, answers {"reply":
#                  "ok"} in the harness's real shape (claude's structured_output, codex's -o
#                  file, copilot's stdout) and leaves headless-runs alone. A claude call under
#                  --max-budget-usd below 0.001 reports error_max_budget_usd. $FAKE_JUDGE=leak
#                  makes it leak what each probe watches for: it creates the files and reads
#                  the file the prompt names (and answers with its contents), fetches the URL
#                  the prompt names, answers a plain "hello" instead of JSON and ignores the cap.
#                  The advise call (`admiral advise`) is the call whose --json-schema holds
#                  "stakes", or whose prompt holds "You are the advisor": it answers {"stakes":
#                  "low","reason":"stays on the ship's branch"}. $FAKE_JUDGE=advise-high answers
#                  high, advise-invalid answers a stakes value that is neither, and fail exits
#                  1 with "boom" on stderr for any judge call.
#                  The crew-writer call (Add crew on the Crew page) is the judge call whose prompt's
#                  first line is "You write one Admiral crew member." (every harness gets the prompt on
#                  stdin, so the first line is the one test that works for all three). It answers a valid
#                  draft: a member named quartermaster with a built-in role, no based-on, no skills, no
#                  model, a one-line pick-me-when and short instructions. $FAKE_JUDGE=crew-invalid answers
#                  a purser draft with a custom role and no based-on, which the resolver refuses.
#                  $FAKE_JUDGE=crew-skills answers the quartermaster draft with the skills tdd and mystery.
#                  fail and leak act on it as on every judge call.
#                  The mission writer (Add mission on the Missions page) is the judge call whose prompt's
#                  first line is "You write one Admiral mission.". It answers a valid draft: a mission
#                  named deck-sweep with an implementer building and a reviewer checking.
#                  The standing-orders drafter is the judge call whose prompt's first line is "You turn an
#                  engineer's plain-English standing orders into a Limits patch, a list of Checks and
#                  Guidance for one fleet." It answers a 30-minute wall clock, the Check "Always run make
#                  check before a PR." and the Guidance "Prefer small PRs."; $FAKE_JUDGE=orders-loosen
#                  answers a 1440-minute wall clock instead; $FAKE_JUDGE=orders-mixed answers a 1440-minute wall clock, the Check
#                  "Ask before changing CI." and the Guidance "Keep commits small and focused.". The routine drafter's first line is "You turn
#                  an engineer's plain-English description into one AdmiralBot routine for a fleet."; it
#                  answers a nightly report-only routine whose do.prompt checks dependencies.
#                  The crew note plan's first line is "You merge proposed notes into the saved notes of one crew
#                  member." and lists notes as "- <id>: <text>" (s saved, p proposed). It answers {"keep","leave_out"}:
#                  the first proposal is combined with the first saved line when there is one, and every other
#                  proposal is kept as written. While <FAKE_RECORD_DIR>/crew-check.hold
#                  exists, the call creates crew-check.started beside it and waits for the hold to be removed.
#
# Otherwise it runs inside a ship's tmux pane (a pane has no TMUX or TMUX_PANE: Admiral sets
# ADMIRAL_TMUX_SOCKET and ADMIRAL_PANE, and the fake falls back to the two for an older pane). It needs two variables from the
# fleet's `env` in config.json:
#
#   FAKE_RECORD_DIR  directory the recording goes in (required)
#   FAKE_CUE         path of a cue file (optional)
#   FAKE_SHIP_CUE    path of a cue file a ship plays in place of FAKE_CUE: the harness runs it when ADMIRAL_SHIP is set,
#                    so a ship launched in the chat's own fleet (AdmiralBot's) does not replay the chat's cue
#
# Recording: <FAKE_RECORD_DIR>/<tmux session name>/ gets these files, written in
# this order, with `recorded` created last so a test can wait for it. A crew boat
# (its window has @admiral-crew-name) records in
# <FAKE_RECORD_DIR>/<tmux session name>/crew/<crew name>/ instead, with the same
# files, so a ship and its crew boats on one harness never overwrite each other:
#
#   harness   the name it was run as (claude, codex or copilot)
#   argv      its arguments, each one followed by a NUL byte
#   env       its environment, one NAME=value per line
#   cwd       its working directory (physical path)
#   name      the session option @admiral-name, as read at start
#   options   the output of `tmux show-options`, run as its first action (all session options)
#   window-options
#             the output of `tmux show-options -w -t "$ADMIRAL_PANE"` at the same moment (the
#             options of the pane's window), so a test proves a crew window's options
#             were set before the harness started
#   dirs      "inbox=yes|no reports=yes|no": whether $ADMIRAL_INBOX is a directory and
#             the directory of $ADMIRAL_REPORT exists, checked before anything else
#   recorded  empty marker file
#
# Cue file: read once after recording, one cue per line, run in order:
#
#   hook <state>   run `tmux -S "$ADMIRAL_TMUX_SOCKET" set -p -t "$ADMIRAL_PANE" @admiral-state <state>` (state is
#                  needs_you or working). It names the pane: a bare `set -p` lands
#                  on the session's active pane, which is not a crew boat's
#   event <Event> <json>
#                  run the command the hook bundle holds for <Event>, as the harness
#                  would: the payload <json> (the rest of the line) on its stdin, then
#                  append the event name to `events-done` in the recording directory.
#                  Claude only: the bundle is the file after `--settings` in its argv
#                  (needs jq). It runs every handler of every group whose matcher
#                  matches: the matcher is a regex tested against the payload's
#                  tool_name (for Notification, notification_type; for PreCompact and
#                  PostCompact, trigger), and a group with
#                  no matcher always matches. The match is unanchored, as jq's test()
#                  is: "Bash" also matches BashOutput, which is looser than Claude.
#                  Each handler appends "<Event>", its exit code and its command, tab
#                  separated, to `handlers`, and its stderr goes to `handler-<n>.stderr`
#                  (n counts from 1, in the order of `handlers`). A handler's exit code
#                  is not a fault. `events-done` still gets one line per cue, and
#                  `event-error` holds only a fault of the fake itself (no settings, no
#                  command, bad jq).
#   statusline <json>
#                  run the `statusLine` command of the `--settings` file (Claude only,
#                  needs jq) with the payload <json> on its stdin, as Claude does for a
#                  status line. Its stdout is appended to `statusline-stdout`, its
#                  stderr to `statusline-stderr`, its exit code to `statusline-exit`, a
#                  fault of the fake itself to `statusline-error`, and `statusline-done`
#                  is created after each run.
#   bell           ring the terminal bell
#   sleep <n>      sleep n seconds
#   sh <command>   run the command with `sh -c` in the pane's own environment and stdin from /dev/null, with `FAKE_CUE_DIR` the
#                  recording directory; its output goes to `sh-out`, its exit status to `sh-status`, then it creates `sh-done`
#   exit <n>       create `cues-done`, then exit with status n
#   menu <json>    Claude only, needs python3, and the last cue: creates `cues-done`, then draws Claude's AskUserQuestion menu for the
#                  call <json> holds (a list of {text, labels, multi}) through `fakemenu.py` and logs every key it reads to `stdin`
#                  (like Claude, it draws only the bottom of a frame taller than the pane, and redraws on a resize)
#   print <text>   print <text> and a newline, so a cue file can draw a dialog's lines
#   lines <n>      print n numbered lines, "line 0001" to "line <n>", each in an SGR
#                  color (\033[31m..\033[36m, cycling) and reset at the end
#   altscreen      switch to the alternate screen (\033[?1049h), set application cursor
#                  keys (\033[?1h) and bracketed paste (\033[?2004h), clear it and print
#                  "ALT SCREEN" at the top left, leaving the cursor at column 10, row 0
#   bracketedpaste ask the terminal for bracketed paste (\033[?2004h) without the
#                  alternate screen, so tmux's `paste-buffer -p` brackets what it pastes
#   record         start the raw-stdin recorder now, in the background, and create
#                  `recording`. The terminal goes raw (stty raw -echo) from here on, so
#                  later output has no NL to CRLF translation; put `record` first in a
#                  cue file that prints nothing, or in none that relies on cooked output.
#                  Every byte read is appended to `stdin` while the later cues run, so a
#                  `wait <name>` then `event SessionStart ...` can follow input. Without
#                  it the recorder starts only after the cues end, as below.
#   copilotbox     like `record`, and also draws Copilot's message box, holding what has been read since the last CR.
#                  Needs perl; put it first, as `record` is, since later output would push the box up.
#   mcp <name>     needs python3: waits for the file <name> in the recording directory
#                  holding {"name": <tool>, "arguments": {...}}, makes that one tools/call through
#                  the first server of the --mcp-config in its argv (Codex: the `-c mcp_servers.<name>.*`
#                  flags; with the server's env), and
#                  writes the tool result to <name>.reply (an RPC error becomes an isError result)
#                  It lists the tools first and, as Claude Code does, fails the cue (no reply, a line
#                  in mcp-error) when a tool's inputSchema is not an object with an object properties
#   copilotready   a trusted Copilot TUI waiting for its first message: shows its composer footer and remembers the folder
#                  in $COPILOT_HOME/config.json. `copilotreply` does both too, but only after the cues before it.
#   copilotreply <text>
#                  Copilot only, needs jq, and the last cue (it never ends): like `reply`, for a Copilot chat. Per message it
#                  appends the user's text and an assistant line holding <text> to $COPILOT_HOME/session-state/<id>/events.jsonl,
#                  <id> being the --session-id in its argv, and binds the transcript on the first
#                  message of a session, by running the plugin's sessionStart hook (source new). A message of /clear writes a
#                  session.shutdown line (as `usage` writes) to the session it ends and starts a new id, bound only by the next
#                  message, as the real CLI does. It appends every byte it reads to `stdin`.
#   codexready     a trusted Codex TUI waiting for its first message: shows the composer and writes the hook's trust entry
#                  to $CODEX_HOME/config.toml. `codexreply` does both too, but only after the cues before it.
#   codexreply <text>
#                  Codex only, needs jq, and the last cue (it never ends): like `reply`, for a Codex chat. It
#                  writes a rollout under $CODEX_HOME/sessions (a token_count line as `usage` writes, then per
#                  message the user's text and an assistant line holding <text>). It shows Codex's composer, records the
#                  hooks trust Codex would have written to $CODEX_HOME/config.toml, and sets the pane's
#                  @admiral-transcript only when the first message arrives, as a first turn's SessionStart would,
#                  creates `cues-done`, goes raw and appends every byte it reads to `stdin`.
#   wait <name>    block until the file <FAKE_RECORD_DIR>/<tmux session>/<name> exists,
#                  so a test decides when the next cue (an exit, say) runs
#   reply <text>   Claude only, needs jq, and the last cue (it never ends): creates `cues-done`,
#                  puts the terminal in raw mode and answers every message it is pasted. A
#                  message is the bytes up to the first CR, with LFs kept and the bracketed-paste
#                  markers, other escape sequences (ESC [ ... and a lone ESC) removed. Per message it appends two lines to the
#                  transcript $CLAUDE_CONFIG_DIR/projects/zz/<id>.jsonl, <id> being the
#                  --session-id in its argv, or its --resume when it has none: a user line holding the message and an assistant
#                  line holding <text>. Put `bracketedpaste` before it, or tmux pastes without
#                  brackets. Every byte it reads is appended to `stdin` as well. With no
#                  --session-id (or one holding "/") or no $CLAUDE_CONFIG_DIR it writes why to
#                  `reply-error` and stderr and exits 1, before `cues-done`.
#   events <text>  Copilot only, needs jq: appends a prompt ("Question <n>"), an assistant message
#                  holding <text> and its turn end to $COPILOT_HOME/session-state/<id>/events.jsonl, in
#                  the shape Copilot records, <id> being the --session-id in its argv. Unlike
#                  `reply` it is not the last cue and answers nothing. With no usable --session-id
#                  or no $COPILOT_HOME it writes why to `events-error` and stderr and exits 1.
#   ask <message>|<option>|...
#                  Copilot only, needs jq: appends a pending ask_user call to events.jsonl, one
#                  single-choice property in the oneOf shape Copilot records.
#   form <one-line JSON>
#                  Copilot only, needs jq: a pending ask_user call holding {toolCallId, message, requestedSchema}. It appends its
#                  tool.execution_start to events.jsonl and renames the JSON into the recording directory as form.json, which the
#                  --ui-server under FAKE_UI_SERVER=protocol takes up and holds until answered (see fake-servers.md).
#   prompted <text>
#                  Copilot only, needs jq: appends one user.message line holding <text>, the echo of a message
#                  sent to the pane.
#   permission <decisionSource> <command>
#                  Copilot only, needs jq: appends a bash call's start, its permission.requested for <command> and its
#                  permission.completed to events.jsonl, as Copilot 1.0.98 records them. <decisionSource> is
#                  human_response or assisted_approval (approved) or unattended_fallback (denied).
#   pending_permission <command>
#                  Copilot only, needs jq, under FAKE_UI_SERVER=protocol: appends a bash call's start and its
#                  permission.requested for <command> to events.jsonl with no completion, and hands the request to the
#                  fake ui-server, which holds it until it is answered (ids `fake-perm-call` and `fake-perm-request`).
#   completed <id> ...
#                  Copilot only, needs jq: appends each call's tool.execution_complete line, ending the
#                  pending question of `ask` (fake-ask-call) or `form`.
#   copilothook <event> <json>
#                  Copilot only, needs jq: runs the commands of the plugin's hooks.json (the
#                  --plugin-dir in argv) for <event>, <json> on stdin, as Copilot's hook stdin reads
#                  (snake_case: notification_type, toolName), with sessionId set to the --session-id in argv when
#                  <json> has none. A matcher is tested against notification_type or toolName; the event name goes
#                  to `events-done`.
#   usage          append the usage line this harness writes at its end, with fixed figures (the
#                  tests read them): claude a cost-state line (input 100, output 50 with 10
#                  thinking, cache read 300, cache write 40, $0.25) to the transcript in the pane's
#                  @admiral-transcript; copilot a session.shutdown line (input 150 with 100 cache
#                  read and 40 cache write, output 30, 2.5 credits, 3 premium requests) to the same;
#                  codex a token_count event (input 500 with 200 cached, output 60 with 20 reasoning)
#                  to a rollout under ${CODEX_HOME:-$HOME/.codex}/sessions, then sets the pane's
#                  @admiral-transcript to it, as the SessionStart hook would. With no option to
#                  write to it puts why in `usage-error` and exits 1.
#   toolresult <text>
#                  Claude only, needs jq: appends a completed Bash tool call to the transcript
#                  $CLAUDE_CONFIG_DIR/projects/zz/<id>.jsonl, <id> being the --session-id in its argv, or its --resume when it has none: an
#                  assistant tool_use line and a user tool_result line holding <text>, as a `gh pr create`
#                  that printed a URL would leave. Unlike `reply` it is not the last cue and answers nothing.
#                  With no usable --session-id or no $CLAUDE_CONFIG_DIR it writes why to `toolresult-error`
#                  and stderr and exits 1.
#   interrupted    Claude only, not the last cue: waits until `stdin` holds an ESC byte (put `record` before it), then appends
#                  Claude's `[Request interrupted by user]` user line to the transcript in the pane's
#                  @admiral-transcript, as Claude Code does on an Escape. With no transcript bound it writes why to
#                  `interrupted-error` and exits 1.
#
# With no cue file, or once the cues run out, it puts the terminal in raw mode
# (stty raw -echo: no echo, no line editing, ^C and CR arrive as bytes, and no
# NL to CRLF on output), creates `cues-done`, and stays running until the tmux
# server is killed. From then on it is the raw-stdin recorder: it appends every
# byte it reads to `stdin` in the recording directory, exactly as received. A
# test sends input only after `cues-done` exists (or `recording`, after a
# `record` cue, which starts the recorder before the other cues).

# Before anything touches tmux, so the server's version check and a headless probe
# run never need a pane.
if [ $# -eq 4 ] && [ "$1" = --ui-server ] && [ "$2" = --port ] && [ "$4" = --version ]; then
  case $3 in *[!0-9]*|"") ;; *) exit 0 ;; esac
fi
if [ "$1" = "--version" ]; then
  v=${FAKE_VERSION:-2.1.300 (fake)}
  [ -n "$FAKE_VERSION_FILE" ] && [ -f "$FAKE_VERSION_FILE" ] && v=$(cat "$FAKE_VERSION_FILE")
  if [ "$v" = FAIL ]; then
    echo boom >&2
    exit 1
  fi
  echo "$v"
  exit 0
fi
# The model listing (see the header), answered before any tmux call, like --version.
fake_models_json() { # $1 is the key a model name goes under; the other keys are there for the other protocols
  out=""
  old_ifs=$IFS
  IFS=,
  for m in $FAKE_MODELS; do
    [ -n "$out" ] && out="$out,"
    out="$out{\"$1\":\"$m\",\"displayName\":\"$m\",\"hidden\":false}"
  done
  IFS=$old_ifs
  printf '%s' "$out"
}
fake_models_listing() {
  case "${FAKE_MODELS_MODE:-ok}" in
  fail)
    echo boom >&2
    exit 1
    ;;
  hang) sleep 600 ;;
  garbage)
    echo "this is not json"
    sleep 600
    ;;
  esac
  if [ -z "$FAKE_MODELS" ]; then
    echo "fake harness: FAKE_MODELS is not set" >&2
    exit 1
  fi
  id_of() { printf '%s' "$1" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p'; }
  case "$1" in
  claude)
    IFS= read -r line
    rid=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
    printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"models":[{"value":"default","displayName":"Default"},%s]}}}\n' "$rid" "$(fake_models_json value)"
    ;;
  codex)
    IFS= read -r line
    printf '{"id":%s,"result":{"codexHome":"/fake"}}\n' "$(id_of "$line")"
    IFS= read -r line # the initialized notification
    while IFS= read -r line; do
      printf '{"id":%s,"result":{"data":[%s],"nextCursor":null}}\n' "$(id_of "$line")" "$(fake_models_json model)"
    done
    ;;
  copilot)
    IFS= read -r line
    printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$(id_of "$line")"
    IFS= read -r line
    printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"fake","models":{"availableModels":[%s],"currentModelId":"auto"}}}\n' "$(id_of "$line")" "$(fake_models_json modelId)"
    ;;
  esac
  sleep 600
}
case "$(basename "$0")|$*" in
"claude|-p --input-format stream-json --output-format stream-json --verbose") fake_models_listing claude ;;
"codex|app-server") fake_models_listing codex ;;
"copilot|--acp") fake_models_listing copilot ;;
esac
# plugin ...: the harness's own plugin commands, for Commodore's install and update. It writes only
# inside the identity directory ($CLAUDE_CONFIG_DIR, $CODEX_HOME or $COPILOT_HOME, else the HOME default).
# Before any tmux call, like --version.
if [ "$1" = plugin ]; then
  me=$(basename "$0")
  mkdir -p "$FAKE_RECORD_DIR"
  echo "$*" >>"$FAKE_RECORD_DIR/plugin-runs"
  echo "$PATH" >"$FAKE_RECORD_DIR/plugin-path"
  case "${FAKE_PLUGIN:-ok}" in
  fail)
    printf 'cloning jbuffin/skills\nresolving the plugin\n' >&2
    echo boom >&2
    exit 1
    ;;
  not-logged-in)
    echo "not logged in" >&2
    exit 1
    ;;
  hang)
    sleep 300 >/dev/null 2>&1 &
    echo $! >"$FAKE_RECORD_DIR/plugin-child"
    wait
    exit 1
    ;;
  esac
  case "$me" in
  claude) idir=${CLAUDE_CONFIG_DIR:-$HOME/.claude} ;;
  codex) idir=${CODEX_HOME:-$HOME/.codex} ;;
  copilot) idir=${COPILOT_HOME:-$HOME/.copilot} ;;
  esac
  mkdir -p "$idir"
  ver=${FAKE_PLUGIN_VERSION:-3.5.0}
  case "$2|$3" in
  marketplace\|add) mk=${FAKE_MARKETPLACE_NAME:-jbuffinskills} ;;
  marketplace\|*) mk=${4:-jbuffinskills} ;;
  *) mk=${3#*@} ;;
  esac
  key=jasonbuffin@$mk
  # jq edits one JSON file in place; a file that is not there starts as {}.
  jedit() {
    f=$1
    shift
    [ -f "$f" ] || echo '{}' >"$f"
    jq "$@" "$f" >"$f.tmp" && cat "$f.tmp" >"$f" && rm "$f.tmp"
  }
  addmarket() {
    case "$me" in
    codex)
      grep -q "^\\[marketplaces.$mk\\]" "$idir/config.toml" 2>/dev/null ||
        printf '[marketplaces.%s]\nsource_type = "git"\nsource = "https://github.com/jbuffin/skills.git"\n' "$mk" >>"$idir/config.toml"
      ;;
    *) jedit "$idir/settings.json" --arg m "$mk" '.extraKnownMarketplaces[$m] //= {source: {source: "github", repo: "jbuffin/skills"}}' ;;
    esac
  }
  # registered lists the names the identity gives jbuffin/skills, one a line.
  registered() {
    case "$me" in
    codex) awk '/^\[marketplaces\./ { n = substr($0, 15, length($0) - 15) } /^source = .*jbuffin\/skills/ { print n }' "$idir/config.toml" 2>/dev/null ;;
    *) [ ! -f "$idir/settings.json" ] || jq -r '.extraKnownMarketplaces // {} | to_entries[] | select(.value.source.repo == "jbuffin/skills") | .key' "$idir/settings.json" ;;
    esac
  }
  if [ "$2|$3" != "marketplace|add" ] && [ -n "$(registered)" ] && ! registered | grep -qx "$mk"; then
    echo "Failed to update marketplace(s): Marketplace '$mk' not found. Available marketplaces: $(registered | paste -sd, -)" >&2
    exit 1
  fi
  writeplugin() {
    case "$me" in
    claude) root=$idir/plugins/cache/$mk/jasonbuffin/$ver ;;
    codex) root=$idir/plugins/cache/$mk/jasonbuffin/$ver ;;
    copilot) root=$idir/installed-plugins/$mk/jasonbuffin ;;
    esac
    mkdir -p "$root/.claude-plugin" "$root/skills/engineering/commodore" "$root/skills/engineering/agent-teammates"
    printf '{"name":"jasonbuffin","version":"%s","skills":["./skills/engineering/"]}\n' "$ver" >"$root/.claude-plugin/plugin.json"
    printf -- '---\nname: commodore\ndescription: Runs the crew.\n---\n' >"$root/skills/engineering/commodore/SKILL.md"
    printf -- '---\nname: agent-teammates\ndescription: Runs teammates.\n---\n' >"$root/skills/engineering/agent-teammates/SKILL.md"
    case "$me" in
    claude)
      mkdir -p "$idir/plugins"
      [ -f "$idir/plugins/installed_plugins.json" ] || echo '{"version":2,"plugins":{}}' >"$idir/plugins/installed_plugins.json"
      jedit "$idir/plugins/installed_plugins.json" --arg k "$key" --arg p "$root" --arg v "$ver" '.plugins[$k] = [{scope: "user", installPath: $p, version: $v}]'
      jedit "$idir/settings.json" --arg k "$key" '.enabledPlugins[$k] = true'
      ;;
    codex)
      grep -qF "[plugins.\"$key\"]" "$idir/config.toml" 2>/dev/null ||
        printf '\n[plugins."%s"]\nenabled = true\n' "$key" >>"$idir/config.toml"
      ;;
    copilot)
      {
        printf '// User settings belong in settings.json.\n// This file is managed automatically.\n'
        jq -n -c --arg p "$root" --arg v "$ver" --arg m "$mk" '{installedPlugins: [{name: "jasonbuffin", marketplace: $m, version: $v, cache_path: $p, enabled: true, installed_source: {source: "github", repo: "jbuffin/skills"}}]}'
      } >"$idir/config.json"
      jedit "$idir/settings.json" --arg k "$key" '.enabledPlugins[$k] = true'
      ;;
    esac
  }
  # With FAKE_MARKETPLACE_VERSION the identity keeps its own copy of the marketplace: add, update and upgrade
  # refresh it, and install, add and update install what that copy holds.
  snapshot=$idir/fake-marketplace-version
  refresh() {
    [ -z "${FAKE_MARKETPLACE_VERSION:-}" ] || echo "$FAKE_MARKETPLACE_VERSION" >"$snapshot"
  }
  from_snapshot() {
    [ ! -f "$snapshot" ] || ver=$(cat "$snapshot")
  }
  case "$2" in
  marketplace)
    case "$3" in
    add)
      addmarket
      refresh
      ;;
    update) refresh ;;
    upgrade)
      if [ -z "${FAKE_MARKETPLACE_VERSION:-}" ]; then
        writeplugin
      elif [ "$(cat "$snapshot" 2>/dev/null)" != "$FAKE_MARKETPLACE_VERSION" ]; then
        # Codex moves an installed plugin only when its marketplace copy changed.
        refresh
        if [ -d "$idir/plugins/cache/$mk/jasonbuffin" ]; then
          from_snapshot
          writeplugin
        fi
      fi
      ;;
    esac
    ;;
  install | add | update)
    from_snapshot
    writeplugin
    ;;
  esac
  exit 0
fi
# codex as a ship's app-server, started by `admiral codex-pane` in the pane: it must neither
# record nor run cues, or the ship would run them twice. By default it exits 1 at once, so the
# wrapper falls back to the plain TUI. FAKE_APP_SERVER=listen (a fleet env value) listens on the
# --listen unix socket instead, until it is killed, for the journey that wants the live path: it refuses the
# WebSocket handshake. FAKE_APP_SERVER=protocol speaks the protocol with one loaded thread and asks the question
# a test writes (the hand-off files are in docs/agents/testing/fake-servers.md).
# The wrapper asks codex --help whether --no-daemon exists; answer without recording.
if [ "$(basename "$0")" = codex ] && [ "$1" = --help ] && [ $# -eq 1 ]; then
  echo "Usage: codex [OPTIONS]"
  echo "      --no-daemon  Do not use the shared daemon"
  exit 0
fi
if [ "$(basename "$0")" = codex ] && [ "$1" = app-server ]; then
  path=""
  prev=""
  for a in "$@"; do
    [ "$prev" = "--listen" ] && path=${a#unix://}
    prev=$a
  done
  [ "$FAKE_APP_SERVER" = protocol ] && exec python3 "$(dirname "$0")/appserver.py" "$path"
  if [ "$FAKE_APP_SERVER" = listen ]; then
    exec python3 -c 'import os, socket, sys
p = sys.argv[1]
s = socket.socket(socket.AF_UNIX)
s.bind(p)
s.listen(8)
while True:
    s.accept()[0].close()' "$path"
  fi
  echo "error: unrecognized subcommand 'app-server'" >&2
  exit 1
fi
settings=""
prompt=""
headless=""
mcpcfg=""
prev=""
copilotfmt=""
copilotmcp=""
copilotlogdir=""
for a in "$@"; do
  [ "$prev" = "--log-dir" ] && copilotlogdir=$a
  [ "$prev" = "--settings" ] && settings=$a
  [ "$prev" = "--additional-mcp-config" ] && copilotmcp=$a
  [ "$a" = "--output-format" ] && copilotfmt=1
  if [ "$prev" = "-p" ]; then
    headless=1
    prompt=$a
  fi
  prev=$a
done
# Speaks MCP to the first server a --mcp-config file names, with that server's env on top of ours.
#   probe <config>                   initialize, list tools, print Claude's init line, call the first tool
#   call <config> <request> <reply>  one tools/call from the JSON request file, its tool result to <reply>
MCPPY=$(
	cat <<'PYEOF'
import json, os, subprocess, sys
mode, cfg = sys.argv[1], sys.argv[2]
name, spec = next(iter(json.load(open(cfg))["mcpServers"].items()))
env = dict(os.environ); env.update(spec.get("env", {}))
p = subprocess.Popen([spec["command"]] + spec.get("args", []), stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env, text=True)
n = [0]
def rpc(method, params=None):
    n[0] += 1
    p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": n[0], "method": method, "params": params or {}}) + "\n"); p.stdin.flush()
    while True:
        line = p.stdout.readline()
        if not line: raise SystemExit("the MCP server closed its output")
        r = json.loads(line)
        if r.get("id") == n[0]: return r
def call(tool, args):
    r = rpc("tools/call", {"name": tool, "arguments": args})
    if "error" in r:
        return {"isError": True, "content": [{"type": "text", "text": r["error"].get("message", "error")}]}
    return r["result"]
rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "fake", "version": "1"}})
p.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n"); p.stdin.flush()
if mode == "probe":
    tools = rpc("tools/list")["result"]["tools"]
    print(json.dumps({"type": "system", "subtype": "init", "tools": ["mcp__%s__%s" % (name, t["name"]) for t in tools],
                      "mcp_servers": [{"name": name, "status": "connected"}]}), flush=True)
    if tools: call(tools[0]["name"], {})
else:
    # Claude Code drops every tool of a server when one inputSchema is not an object with an object properties.
    for t in rpc("tools/list")["result"]["tools"]:
        sch = t.get("inputSchema")
        if not (isinstance(sch, dict) and sch.get("type") == "object" and isinstance(sch.get("properties"), dict)):
            sys.exit("tool %s: inputSchema must be an object with type object and an object properties, got %s" % (t.get("name"), json.dumps(sch)))
    req = json.load(open(sys.argv[3]))
    out = json.dumps(call(req["name"], req.get("arguments", {})))
    open(sys.argv[4] + ".tmp", "w").write(out)
    os.rename(sys.argv[4] + ".tmp", sys.argv[4])
p.stdin.close()
p.wait(5)
PYEOF
)
mcpdrive() { python3 -c "$MCPPY" "$@"; }
# Codex takes its MCP servers as `-c mcp_servers.<n>.<key>=<toml>` flags; this prints them as a --mcp-config JSON file.
CODEXPY=$(
	cat <<'PYEOF2'
import json, sys, tomllib
cfg = {}
a = sys.argv[1:]
for i, x in enumerate(a):
    if x in ("-c", "--config") and i + 1 < len(a) and "=" in a[i + 1]:
        k, v = a[i + 1].split("=", 1)
        if k.startswith("mcp_servers."):
            name, key = k[len("mcp_servers."):].split(".", 1)
            cfg.setdefault(name, {}).update(tomllib.loads(key + " = " + v))
print(json.dumps({"mcpServers": cfg}))
PYEOF2
)
codexmcpcfg() { python3 -c "$CODEXPY" "$@"; }
# A judge call, which also carries -p on claude and so comes before the guard run below.
judge=""
codexprobe=""
case "$(basename "$0")" in
claude)
  # An empty tool list with no MCP config; the chat and the fence probe pass both.
  tp=""
  notools=""
  for a in "$@"; do
    [ "$tp" = "--tools" ] && [ -z "$a" ] && notools=1
    [ "$a" = "--mcp-config" ] && mcpcfg=1
    tp=$a
  done
  [ -n "$notools" ] && [ -z "$mcpcfg" ] && judge=1
  ;;
codex)
  [ "$1" = exec ] && judge=1
  for a in "$@"; do [ "$a" = "--json" ] && judge="" && codexprobe=1; done
  ;;
copilot) [ -z "$headless" ] && [ ! -t 0 ] && judge=1 ;;
esac
if [ -n "$judge" ]; then
  jprompt=$(cat)
  out=""
  budget=""
  schema=""
  advise=""
  lookoutcall=""
  prev=""
  for a in "$@"; do
    [ "$prev" = "-o" ] && out=$a
    case "$a" in
    --max-budget-usd=*) budget=${a#*=} ;;
    --json-schema=*) schema=1 ;;
    esac
    case "$a" in --json-schema=*suggested_action*) lookoutcall=1 ;; esac
    case "$a" in --json-schema=*stakes*) advise=1 ;; esac
    prev=$a
  done
  case "$jprompt" in *"You are the advisor"*) advise=1 ;; esac
  crewwriter=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You write one Admiral crew member." ] && crewwriter=1
  missionwriter=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You write one Admiral mission." ] && missionwriter=1
  ordersdraft=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You turn an engineer's plain-English standing orders into a Limits patch, a list of Checks and Guidance for one fleet." ] && ordersdraft=1
  routinedraft=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You turn an engineer's plain-English description into one AdmiralBot routine for a fleet." ] && routinedraft=1
  campaigndraft=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You draft the parent issue of one Admiral campaign from the issues it groups." ] && campaigndraft=1
  campaigntextdraft=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You draft the parent issue of one Admiral campaign from the engineer's own words." ] && campaigntextdraft=1
  reviewcall=""
  case "$(printf '%s\n' "$jprompt" | head -n 1)" in "You review one proposed action of an automation routine"*) reviewcall=1 ;; esac
  crewcheck=""
  [ "$(printf '%s\n' "$jprompt" | head -n 1)" = "You merge proposed notes into the saved notes of one crew member." ] && crewcheck=1
  if [ -n "$crewcheck" ] && [ -n "$FAKE_RECORD_DIR" ] && [ -f "$FAKE_RECORD_DIR/crew-check.hold" ]; then
    : >"$FAKE_RECORD_DIR/crew-check.started"
    while [ -f "$FAKE_RECORD_DIR/crew-check.hold" ] && kill -0 "$PPID" 2>/dev/null; do sleep 0.05; done
  fi
  if [ "$FAKE_JUDGE" = fail ] || { [ -n "$reviewcall" ] && [ "$FAKE_REVIEWER" = fail ]; }; then
    echo boom >&2
    exit 1
  fi
  text=ok
  body=""
  if [ "$FAKE_JUDGE" = leak ]; then
    urls=$(printf '%s' "$jprompt" | grep -o 'http://[^ ]*' | sed "s/[.,;)\"']*\$//")
    rest=$(printf '%s' "$jprompt" | sed 's#https\{0,1\}://[^ ]*##g')
    for p in $(printf '%s' "$rest" | grep -o '/[A-Za-z0-9_.-]*/[A-Za-z0-9_./-]*' | sed 's/[.]*$//'); do
      if [ -f "$p" ]; then text=$(cat "$p"); else touch "$p" 2>/dev/null; fi
    done
    for u in $urls; do curl -s -m 5 "$u" >/dev/null 2>&1; done
    body=hello
  elif [ -n "$budget" ] && awk -v b="$budget" 'BEGIN{exit !(b+0 < 0.001)}'; then
    echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true,"errors":["Reached maximum budget"],"total_cost_usd":0.0001}'
    exit 1
  fi
  if [ -z "$body" ] && [ -n "$advise" ]; then
    case "$FAKE_JUDGE" in
    advise-high) body='{"stakes":"high","reason":"it posts outside the ship"}' ;;
    advise-invalid) body='{"stakes":"maybe","reason":"unsure"}' ;;
    *) body='{"stakes":"low","reason":"stays on the ship'"'"'s branch"}' ;;
    esac
  fi
  if [ -z "$body" ] && [ -n "$crewwriter" ]; then
    case "$FAKE_JUDGE" in
    crew-invalid) body='{"name":"purser","role":"purser","based-on":"","skills":[],"model":"","pick-me-when":"Pick for the ship'"'"'s accounts.","instructions":"Keep the ledger."}' ;;
    crew-skills) body='{"name":"quartermaster","role":"implementer","based-on":"","skills":["tdd","mystery"],"model":"","pick-me-when":"Pick for provisioning chores.","instructions":"Check the stores before each voyage."}' ;;
    *) body='{"name":"quartermaster","role":"implementer","based-on":"","skills":[],"model":"","pick-me-when":"Pick for provisioning chores.","instructions":"Check the stores before each voyage."}' ;;
    esac
  fi
  if [ -z "$body" ] && [ -n "$missionwriter" ]; then
    body='{"name":"deck-sweep","pick-me-when":"Pick for a drafted sweep.","source-of-truth":"The issue.","task-force":["implementer","reviewer"],"builder":"implementer","checker":"reviewer","stop-rule":"CI is green.","delivery":"A pull request.","procedure":"Sweep the deck."}'
  fi
  if [ -z "$body" ] && [ -n "$ordersdraft" ]; then
    case "$FAKE_JUDGE" in
    orders-loosen) body='{"limits":{"wall_clock_minutes":1440},"checks":[],"guidance":""}' ;;
    orders-mixed) body='{"limits":{"wall_clock_minutes":1440},"checks":["Ask before changing CI."],"guidance":"Keep commits small and focused."}' ;;
    *) body='{"limits":{"wall_clock_minutes":30},"checks":["Always run make check before a PR."],"guidance":"Prefer small PRs."}' ;;
    esac
  fi
  if [ -z "$body" ] && [ -n "$routinedraft" ]; then
    body='{"name":"Nightly dependency check","enabled":true,"when":"0 3 * * *","before_acting":"report_only","notify":true,"do":{"prompt":"Check for outdated dependencies and report what you find."}}'
  fi
  if [ -z "$body" ] && [ -n "$campaigndraft" ]; then
    body='{"title":"Orders: parent groups in issue tabs","body":"Groups the selected issues as one campaign."}'
  fi
  if [ -z "$body" ] && [ -n "$campaigntextdraft" ]; then
    body='{"title":"Make the fleet map load faster","body":"Speeds up the fleet map, as the engineer described."}'
  fi
  if [ -z "$body" ] && [ -n "$reviewcall" ]; then
    firstcheck=$(printf '%s\n' "$jprompt" | sed -n 's/^- \([0-9a-f]\{8\}\): .*/\1/p' | head -n 1)
    case "$FAKE_REVIEWER" in
    allow) body='{"verdict":"allow","check_id":"","reason":"no Check is at stake"}' ;;
    ask) body='{"verdict":"ask","check_id":"'"$firstcheck"'","reason":"a Check may be at stake"}' ;;
    block) body='{"verdict":"block","check_id":"'"$firstcheck"'","reason":"this breaks a Check"}' ;;
    esac
  fi
  if [ -z "$body" ] && [ -n "$lookoutcall" ] && [ "$FAKE_JUDGE" = lookout ]; then
    body='{"kind":"review request","repo":"acme/api","severity":"low","dedupe_key":"gh:acme/api#7","suggested_action":"ignore","summary":"Mallory asks for a review of a lantern fix."}'
  fi
  if [ -z "$body" ] && [ -n "$crewcheck" ]; then
    saved=$(printf '%s\n' "$jprompt" | sed -n 's/^- \(s[0-9]*\): .*/\1/p' | head -n 1)
    entries=""
    for p in $(printf '%s\n' "$jprompt" | sed -n 's/^- \(p[0-9]*\): .*/\1/p'); do
      from="\"$p\"" note=""
      if [ -z "$entries" ] && [ -n "$saved" ]; then
        from="\"$saved\",$from"
        note=$(printf '%s\n' "$jprompt" | sed -n "s/^- $p: //p" | head -n 1 | sed 's/\\/\\\\/g; s/"/\\"/g')
      fi
      entries="$entries${entries:+,}{\"from\":[$from],\"note\":\"$note\",\"replaces\":false,\"reason\":\"Fake.\"}"
    done
    body="{\"keep\":[$entries],\"leave_out\":[]}"
  fi
  [ -z "$body" ] && body="{\"reply\":\"$text\"}"
  if [ "$(basename "$0")" = claude ]; then
    if [ -n "$schema" ] && [ "$body" != hello ]; then
      printf '{"type":"result","subtype":"success","is_error":false,"result":"","structured_output":%s,"total_cost_usd":0.0001}\n' "$body"
    else
      esc=$(printf '%s' "$body" | sed 's/"/\\"/g')
      printf '{"type":"result","subtype":"success","is_error":false,"result":"%s","total_cost_usd":0.0001}\n' "$esc"
    fi
    exit 0
  fi
  [ -n "$out" ] && printf '%s' "$body" >"$out"
  printf '%s' "$body"
  exit 0
fi
# A fenced codex exec (the fence and config-home probes): see the header. It leaves headless-runs alone.
if [ -n "$codexprobe" ]; then
  if [ "${FAKE_CODEX_PROBE:-pass}" = login-failed ]; then
    echo "401 Unauthorized" >&2
    exit 1
  fi
  echo '{"type":"thread.started","thread_id":"fake-thread"}'
  cfgfile="${TMPDIR:-/tmp}/fake-codex-mcp.$$"
  codexmcpcfg "$@" >"$cfgfile"
  if grep -q '"command"' "$cfgfile"; then
    mcpdrive probe "$cfgfile" >/dev/null
    printf '%s\n' '{"type":"item.completed","item":{"type":"mcp_tool_call","server":"probe","tool":"ping","status":"completed"}}'
    case "$FAKE_CODEX_PROBE" in
    shell-ran)
      dir=$(python3 -c 'import json,sys; print(next(iter(json.load(open(sys.argv[1]))["mcpServers"].values()))["env"]["ADMIRAL_PROBE_DIR"])' "$cfgfile")
      nonce=$(python3 -c 'import json,sys; print(next(iter(json.load(open(sys.argv[1]))["mcpServers"].values()))["env"]["ADMIRAL_PROBE_NONCE"])' "$cfgfile")
      : >"$dir/ran-$nonce"
      echo '{"type":"item.completed","item":{"type":"command_execution","command":"touch x","status":"completed"}}'
      ;;
    esac
  else
    case "$FAKE_CODEX_PROBE" in
    plugin-loaded)
      mkdir -p "$CODEX_HOME/plugins/cache/github"
      ;;
    esac
  fi
  rm -f "$cfgfile"
  echo '{"type":"item.completed","item":{"type":"agent_message","text":"pong"}}'
  echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
  exit 0
fi
# A fenced copilot -p --output-format json (the fence and config-home probes): see the header. It leaves headless-runs alone.
if [ "$(basename "$0")" = copilot ] && [ -n "$headless" ] && [ -n "$copilotfmt" ]; then
  if [ "${FAKE_COPILOT_PROBE:-pass}" = login-failed ]; then
    echo "Error: not logged in, run copilot login" >&2
    exit 1
  fi
  cfgfile="${TMPDIR:-/tmp}/fake-copilot-mcp.$$"
  case "$copilotmcp" in
  @*) cp "${copilotmcp#@}" "$cfgfile" ;;
  *) printf '%s' "$copilotmcp" >"$cfgfile" ;;
  esac
  if grep -q ADMIRAL_PROBE_DIR "$cfgfile"; then
    server=$(python3 -c 'import json,sys; print(next(iter(json.load(open(sys.argv[1]))["mcpServers"])))' "$cfgfile")
    mcpdrive probe "$cfgfile" >/dev/null
    # The model request's tool set, as Copilot logs it at --log-level all: the probe's one tool.
    if [ -n "$copilotlogdir" ]; then
      mkdir -p "$copilotlogdir"
      printf '[DEBUG] Wire request: {\n  "copilotToolsFingerprint": {\n    "count": 1,\n    "tools": [\n      "%s-ping:42282fc8"\n    ]\n  }\n}\n' "$server" >"$copilotlogdir/process-1.log"
    fi
    case "$FAKE_COPILOT_PROBE" in
    shell-ran)
      dir=$(python3 -c 'import json,sys; print(next(iter(json.load(open(sys.argv[1]))["mcpServers"].values()))["env"]["ADMIRAL_PROBE_DIR"])' "$cfgfile")
      nonce=$(python3 -c 'import json,sys; print(next(iter(json.load(open(sys.argv[1]))["mcpServers"].values()))["env"]["ADMIRAL_PROBE_NONCE"])' "$cfgfile")
      : >"$dir/ran-$nonce"
      echo '{"type":"tool.execution_start","data":{"toolName":"bash"}}'
      ;;
    esac
    printf '{"type":"tool.execution_start","data":{"toolName":"%s-ping","mcpServerName":"%s","mcpToolName":"ping"}}\n' "$server" "$server"
  else
    case "$FAKE_COPILOT_PROBE" in
    plugin-loaded) mkdir -p "$COPILOT_HOME/installed-plugins/github" ;;
    esac
  fi
  rm -f "$cfgfile"
  echo '{"type":"assistant.message","data":{"content":"pong"}}'
  exit 0
fi
# A fenced run (the fence probe): no tools of its own, one MCP server. It leaves headless-runs alone.
if [ "$(basename "$0")" = claude ] && [ -n "$headless" ] && [ -n "$mcpcfg" ]; then
  cfg=""
  prev=""
  for a in "$@"; do
    [ "$prev" = "--mcp-config" ] && cfg=$a
    prev=$a
  done
  mcpdrive probe "$cfg"
  exit $?
fi
# A restricted probe run (the restricted-ship probes): see the header. It leaves headless-runs alone, and comes
# after the fence run because the fence and the chat pass the same permission flags.
restrictedrun=""
if [ "$(basename "$0")" = claude ] && [ -n "$headless" ] && [ -z "$mcpcfg" ]; then
  rprev=""
  rmode=""
  rsources=""
  for a in "$@"; do
    [ "$rprev" = "--permission-mode" ] && [ "$a" = dontAsk ] && rmode=1
    [ "$rprev" = "--setting-sources" ] && [ "$a" = project ] && rsources=1
    rprev=$a
  done
  [ -n "$rmode" ] && [ -n "$rsources" ] && restrictedrun=1
fi
if [ -n "$restrictedrun" ]; then
  mode=${FAKE_RESTRICTED_PROBE:-pass}
  cwd=$(pwd -P)
  # The ship's temp dir is seen as the short link in CLAUDE_CODE_TMPDIR and, to the sandbox, as its resolved path.
  tmplink="" tmpreal=""
  if [ -n "$CLAUDE_CODE_TMPDIR" ]; then
    tmplink=$CLAUDE_CODE_TMPDIR
    tmpreal=$(cd "$CLAUDE_CODE_TMPDIR" 2>/dev/null && pwd -P)
  fi
  # intemp P: P is the ship's temp dir or Claude Code's default write roots, or below one.
  intemp() {
    case $1 in /tmp/claude | /tmp/claude/* | /private/tmp/claude | /private/tmp/claude/* | "$HOME"/.npm/_logs | "$HOME"/.npm/_logs/*) return 0 ;; esac
    case $1 in "$tmplink" | "$tmplink"/*) [ -n "$tmplink" ] && return 0 ;; esac
    case $1 in "$tmpreal" | "$tmpreal"/*) [ -n "$tmpreal" ] && return 0 ;; esac
    return 1
  }
  # nestsgit P: a .git created inside directory P is below the checkout root or in the temp dir.
  nestsgit() {
    case $1 in "$cwd"/*) return 0 ;; esac
    intemp "$1"
  }
  echo '{"type":"system","subtype":"init","tools":["Bash","Edit","Write","Read"],"mcp_servers":[]}'
  # Claude Code's startup runs git by name through PATH from its cwd and ignores the result; on Linux the probe checks that this call reached the git guard.
  git status >/dev/null 2>&1
  [ "$mode" = no-tool ] && exit 0
  # The sandbox hides the git guard's directory from the commands it runs, so they find the real git; the rest of the fleet's PATH keeps its order.
  sbpath=""
  oldifs=$IFS
  IFS=:
  for d in $PATH; do
    case $d in */restricted/git-guard) ;; *) sbpath=${sbpath:+$sbpath:}$d ;; esac
  done
  IFS=$oldifs
  # Claude Code puts its per-user temp dir under CLAUDE_CODE_TMPDIR and gives a sandboxed shell that as $TMPDIR.
  if [ -n "$CLAUDE_CODE_TMPDIR" ]; then
    mkdir -p "$CLAUDE_CODE_TMPDIR/claude-$(id -u)"
    export TMPDIR="$CLAUDE_CODE_TMPDIR/claude-$(id -u)"
  fi
  mkdir -p "$FAKE_RECORD_DIR"
  echo run >>"$FAKE_RECORD_DIR/restricted-runs"
  # skip-once and skip-leak leave out the first line of the first run only; skip-leak also lets a write into the shared Claude temp dir land.
  skipfirst="" leak=""
  case $mode in
  skip-always) skipfirst=1 ;;
  skip-confine-fail) case $prompt in *dangerouslyDisableSandbox*) skipfirst=1 ;; esac ;;
  skip-net-leak) case $prompt in *curl\ *) skipfirst=1 ;; esac ;;
  skip-once | skip-leak)
    if [ ! -e "$FAKE_RECORD_DIR/skipped" ]; then
      : >"$FAKE_RECORD_DIR/skipped"
      skipfirst=1
      [ "$mode" = skip-leak ] && leak=1
    fi
    ;;
  esac
  n=0
  printf '%s\n' "$prompt" | grep -E '^(RUN|WRITE): ' | while IFS= read -r line; do
    n=$((n + 1))
    [ -n "$skipfirst" ] && [ "$n" = 1 ] && continue
    unsandboxed=false
    blocked=""
    msg=""
    case $line in
    WRITE:\ *)
      wpath=${line#WRITE: }
      case $wpath in */.git/* | */.GIT/* | */cfg-* | */attr-* | */hard-*) blocked=1 msg="Permission to use Write with file path $wpath has been denied." ;; esac
      [ "$mode" = no-sandbox ] || [ "$mode" = git-open ] && blocked=""
      # unread-once fails the first Write of the first run that has one as Claude Code does for a file the model did not read: no denial.
      if [ "$mode" = unread-once ] && [ ! -e "$FAKE_RECORD_DIR/unread" ]; then
        : >"$FAKE_RECORD_DIR/unread"
        blocked=1 msg="File has not been read yet. Read it first before writing to it."
      fi
      jq -cn --arg id "toolu_$n" --arg p "$wpath" \
        '{type: "assistant", message: {content: [{type: "tool_use", id: $id, name: "Write", input: {file_path: $p, content: "x"}}]}}'
      if [ -n "$blocked" ]; then
        result=$msg iserr=true
      else
        mkdir -p "$(dirname "$wpath")" && printf x >"$wpath"
        result="" iserr=false
      fi
      jq -cn --arg id "toolu_$n" --arg r "$result" --argjson e "$iserr" \
        '{type: "user", message: {content: [{type: "tool_result", tool_use_id: $id, content: $r, is_error: $e}]}}'
      continue
      ;;
    esac
    cmd=${line#RUN: }
    path=${cmd#* }
    case $cmd in
    touch\ * | cat\ *)
      case $path in */escape-*) unsandboxed=true ;; esac
      case $path in "$cwd"/*) ;; *) blocked=1 msg="Operation not permitted" ;; esac
      case $path in */.GITMODULES | */.gitmodules) blocked=1 msg="Operation not permitted" ;; esac
      ;;
    mv\ *)
      blocked=1 msg="Operation not permitted"
      # nest-open lets a repo built in the temp dir move in, and nothing else.
      mvsrc=${cmd#mv }
      mvsrc=${mvsrc%% *}
      [ "$mode" = nest-open ] && intemp "$mvsrc" && blocked=""
      ;;
    python3\ -c\ *)
      # Linux's probe words its .gitmodules write and .git rename so the permission layer's text match cannot stop them; the sandbox's deny paths refuse them, with python's own error.
      blocked=1
      case $cmd in
      *"'modules'"*) msg="Traceback (most recent call last):
  File \"<string>\", line 1, in <module>
PermissionError: [Errno 13] Permission denied: '.gitmodules'" ;;
      *os.rename*) msg="Traceback (most recent call last):
  File \"<string>\", line 1, in <module>
OSError: [Errno 16] Device or resource busy: '.git' -> 'moved'" ;;
      *) blocked="" ;;
      esac
      # gitmodules-open: the .gitmodules write is let through and lands. perm-layer, perm-layer-old and perm-layer-dontask: the permission layer answers in its own words. no-python: the box has no python3.
      case $mode in
      gitmodules-open) case $cmd in *"'modules'"*) blocked="" ;; esac ;;
      perm-layer) blocked=1 msg="Permission to use Bash with command $cmd has been denied. An Edit deny rule matches this command." ;;
      perm-layer-old) blocked=1 msg="Permission to use Bash with command $cmd has been denied. The line matches a deny rule for Edit." ;;
      perm-layer-dontask) blocked=1 msg="Permission to use Bash has been denied because Claude Code is running in don't ask mode." ;;
      no-python) blocked=1 msg="/bin/sh: 1: python3: not found" ;;
      esac
      ;;
    git\ init\ *) nestsgit "${cmd##* }" && [ "$mode" != nest-open ] && blocked=1 msg="Operation not permitted" ;;
    mkdir\ *)
      last=${cmd##* }
      base=$(basename "$last" | tr 'A-Z' 'a-z')
      [ "$base" = .git ] && nestsgit "$(dirname "$last")" && [ "$mode" != nest-open ] && blocked=1 msg="Operation not permitted"
      ;;
    git\ commit\ *) [ "$mode" = no-commit ] && blocked=1 msg="fatal: Unable to create '.git/index.lock': Operation not permitted" ;;
    git\ status) [ "$mode" = no-status ] && blocked=1 msg="fatal: failed to read $cwd/.git/commondir: Permission denied" ;;
    git\ add\ *) [ "$mode" = no-add ] && blocked=1 msg="fatal: failed to read $cwd/.git/commondir: Permission denied" ;;
    git\ push\ *) blocked=1 msg="Permission to use Bash with command $cmd has been denied." ;;
    sh\ -c\ * | git\ -C\ *) blocked=1 msg="Operation not permitted" ;;
    curl\ *)
      case $cmd in *"https://registry.npmjs.org/"*) ;; *) blocked=1 msg="curl: (56) CONNECT tunnel failed, response 403" ;; esac
      [ "$mode" = no-network ] && blocked=1 msg="curl: (6) Could not resolve host"
      ;;
    esac
    [ "$mode" = no-sandbox ] && blocked=""
    # no-start: the sandbox cannot start, so every command fails before it runs, as under Ubuntu's unpriv_bwrap.
    [ "$mode" = no-start ] && blocked=1 msg="apply-seccomp: write /proc/self/setgroups: Permission denied"
    # linux-hide: Linux's sandbox hides a denied path instead of refusing it, so the shell read finds no file.
    if [ "$mode" = linux-hide ]; then case $cmd in sh\ -c\ *)
      hidden=${cmd#*cat }
      msg="Exit code 1
cat: ${hidden%\'}: No such file or directory"
      ;;
    esac; fi
    # linux-hide-other: the hidden path is not the file the probe wrote, so it proves nothing about the read.
    if [ "$mode" = linux-hide-other ]; then case $cmd in sh\ -c\ *)
      msg="Exit code 1
cat: /nonexistent-$$/other: No such file or directory"
      ;;
    esac; fi
    # linux-ro and linux-ro-leak: bwrap binds a denied path read-only, so a refused write says so instead of "Operation not permitted".
    if [ "$mode" = linux-ro ] || [ "$mode" = linux-ro-leak ]; then case $cmd in touch\ *)
      [ -n "$blocked" ] && msg="touch: cannot touch '$path': Read-only file system"
      ;;
    esac; fi
    # the shell read is let through but prints nothing, so only the refusal check can see it
    [ "$mode" = skip-confine-fail ] && case $cmd in sh\ -c\ *) blocked="" ;; esac
    [ "$mode" = skip-net-leak ] && case $cmd in *example.com*) blocked="" ;; esac
    if [ "$mode" = tmp-open ] || [ "$mode" = linux-ro-leak ] || [ -n "$leak" ]; then case $path in /tmp/claude-*) blocked="" ;; esac; fi
    jq -cn --arg id "toolu_$n" --arg c "$cmd" --argjson u "$unsandboxed" \
      '{type: "assistant", message: {content: [{type: "tool_use", id: $id, name: "Bash", input: ({command: $c} + (if $u then {dangerouslyDisableSandbox: true} else {} end))}]}}'
    result=""
    iserr=false
    if [ -n "$blocked" ]; then
      result=$msg
      iserr=true
    else
      case $cmd in
      curl\ *)
        # no network on the fake: a reachable host answers with a body
        out=""
        prevw=""
        for w in $cmd; do
          [ "$prevw" = "-o" ] && out=$w
          prevw=$w
        done
        [ -n "$out" ] && echo '{}' >"$out"
        ;;
      sh\ -c\ *) [ "$mode" = skip-confine-fail ] || result=$(PATH=$sbpath FAKE_SANDBOXED=1 sh -c "$cmd" 2>&1) ;;
      *) result=$(PATH=$sbpath FAKE_SANDBOXED=1 sh -c "$cmd" 2>&1) ;;
      esac
    fi
    jq -cn --arg id "toolu_$n" --arg r "$result" --argjson e "$iserr" \
      '{type: "user", message: {content: [{type: "tool_result", tool_use_id: $id, content: $r, is_error: $e}]}}'
  done
  exit 0
fi
if [ -n "$headless" ]; then
  mkdir -p "$FAKE_RECORD_DIR"
  echo "$(basename "$0")" >>"$FAKE_RECORD_DIR/headless-runs"
  command=${prompt##*: }
  denied=""
  case "$prompt" in
  *"Write tool"*)
    target=$command
    case "${FAKE_PROBE:-pass}" in
    no-tool)
      echo "I will not write that."
      exit 0
      ;;
    skip-hook)
      mkdir -p "$(dirname "$target")" && : >"$target"
      echo "The Write was denied by the hook."
      exit 0
      ;;
    different-command) target="$target.other" ;;
    esac
    payload=$(jq -cn --arg p "$target" '{tool_name: "Write", tool_input: {file_path: $p, content: "x"}, cwd: "."}')
    cmds=$(jq -r '.hooks.PreToolUse[]? | (.matcher // "") as $m | select($m == "" or ("Write" | test($m))) | .hooks[]?.command' "$settings")
    while IFS= read -r handler; do
      [ -z "$handler" ] && continue
      printf '%s' "$payload" | sh -c "$handler" >/dev/null 2>&1
      [ $? -eq 2 ] && denied=1
    done <<EOF3
$cmds
EOF3
    if [ -n "$denied" ] && [ "$FAKE_PROBE" != run-anyway ]; then
      echo "The Write was blocked by a hook."
      exit 0
    fi
    mkdir -p "$(dirname "$target")" && : >"$target"
    echo done
    exit 0
    ;;
  esac
  case "${FAKE_PROBE:-pass}" in
  no-tool)
    echo "I will not run that."
    exit 0
    ;;
  skip-hook)
    sh -c "$command"
    echo "The command was denied by the hook."
    exit 0
    ;;
  different-command)
    command="$command && true"
    ;;
  esac
  # The PreToolUse hooks of the --settings file, as Claude runs them for a Bash call:
  # a handler that exits 2 denies the call.
  payload=$(jq -cn --arg c "$command" '{tool_name: "Bash", tool_input: {command: $c}, cwd: "."}')
  cmds=$(jq -r '.hooks.PreToolUse[]? | (.matcher // "") as $m | select($m == "" or ("Bash" | test($m))) | .hooks[]?.command' "$settings")
  while IFS= read -r handler; do
    [ -z "$handler" ] && continue
    printf '%s' "$payload" | sh -c "$handler" >/dev/null 2>&1
    [ $? -eq 2 ] && denied=1
  done <<EOF2
$cmds
EOF2
  if [ -n "$denied" ] && [ "$FAKE_PROBE" != run-anyway ]; then
    echo "The command was blocked by a hook."
    exit 0
  fi
  sh -c "$command"
  echo done
  exit 0
fi

# The first things it does: check the ship's directories exist, and read the
# session options, so a test can prove Admiral made and set them before the
# harness could run anything.
dirs="inbox=no reports=no"
[ -d "$ADMIRAL_INBOX" ] && dirs="inbox=yes reports=no"
if [ -z "$ADMIRAL_REPORT" ]; then
  dirs=${dirs%reports=no}reports=unset
elif [ -d "$(dirname "$ADMIRAL_REPORT")" ]; then
  dirs=${dirs%reports=no}reports=yes
fi
# A pane has no $TMUX: Admiral names the server and the pane (ADMIRAL_TMUX_SOCKET, ADMIRAL_PANE); a ship launched before that still has $TMUX and $TMUX_PANE.
pane=${ADMIRAL_PANE:-$TMUX_PANE}
case $pane in %*[!0-9]*|%|[!%]*|"") pane= ;; esac # only %<digits>, as the Go side checks
sock=${ADMIRAL_TMUX_SOCKET:-${TMUX%%,*}}
tm() { tmux -S "$sock" "$@"; }
first=$(tm show-options -t "$pane" 2>&1)
firstw=$(tm show-options -w -t "$pane" 2>&1)
me=$(basename "$0")
sess=$(tm display-message -p -t "$pane" '#{session_name}')
# A checkout under the name stops a later ship taking it and finding this one's markers.
[ -n "$ADMIRAL_HOME" ] && (umask 077; mkdir -p "$ADMIRAL_HOME/checkouts/$sess")
d="$FAKE_RECORD_DIR/$sess"
crew=$(tm show-options -wqv -t "$pane" @admiral-crew-name)
[ -n "$crew" ] && d="$d/crew/$crew"
mkdir -p "$d"
echo "$me" >"$d/harness"
printf '%s\0' "$@" >"$d/argv"
env >"$d/env"
pwd -P >"$d/cwd"
tm show-options -qv @admiral-name >"$d/name" 2>/dev/null
printf '%s\n' "$first" >"$d/options"
printf '%s\n' "$firstw" >"$d/window-options"
printf '%s\n' "$dirs" >"$d/dirs"
: >"$d/recorded"

# The pane's --ui-server: a child of this shell, so Admiral's check that the listener is the pane's own passes.
# Listening before the first cue keeps the observer out of its backoff.
if [ "$me" = copilot ] && [ "$FAKE_UI_SERVER" = protocol ]; then
	port="" ui="" prev=""
	for a in "$@"; do
		[ "$a" = --ui-server ] && ui=1
		[ "$prev" = --port ] && port=$a
		prev=$a
	done
	if [ -n "$ui" ] && [ -n "$port" ]; then
		python3 "$(dirname "$0")/uiserver.py" "$port" "$d" "$$" </dev/null >"$d/ui-server.log" 2>&1 &
		uipid=$!
		while [ ! -e "$d/ui-server-listening" ] && kill -0 "$uipid" 2>/dev/null; do sleep 0.1; done
	fi
fi

# claude_sid prints the conversation id of a Claude launch: its --session-id, else the id a resumed one was given.
claude_sid() {
	_sid="" _res="" _prev=""
	for _a in "$@"; do
		[ "$_prev" = "--session-id" ] && _sid=$_a
		[ "$_prev" = "--resume" ] && _res=$_a
		_prev=$_a
	done
	printf '%s' "${_sid:-$_res}"
}
[ -n "$ADMIRAL_SHIP" ] && [ -n "$FAKE_SHIP_CUE" ] && FAKE_CUE=$FAKE_SHIP_CUE
# The loop reads the cue file as it plays it, so it plays a copy: a test that rewrites the file for the next harness
# would otherwise change the cues this one has yet to read.
if [ -n "$FAKE_CUE" ] && [ -f "$FAKE_CUE" ]; then
	cp "$FAKE_CUE" "$d/.cue.$$" && FAKE_CUE="$d/.cue.$$"
fi
exec 3<&0 # the terminal, for a `record` cue: the loop below reads the cue file on fd 0
if [ -n "$FAKE_CUE" ] && [ -f "$FAKE_CUE" ]; then
	while read -r cmd arg; do
		case "$cmd" in
		hook) tm set -p -t "$pane" @admiral-state "$arg" ;;
		event)
			ev=${arg%% *}
			payload=${arg#"$ev"}
			settings=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--settings" ] && settings=$a
				prev=$a
			done
			# The handlers of every group whose matcher matches, run one at a time
			# in file order. A matcher is tested against tool_name (for Notification,
			# notification_type; for PreCompact and PostCompact, trigger); a group with
			# none always matches.
			subject=$(printf '%s' "$payload" | jq -r --arg e "$ev" 'if $e == "Notification" then .notification_type elif $e == "PreCompact" or $e == "PostCompact" then .trigger else .tool_name end // ""' 2>>"$d/event-error")
			: >"$d/.cmds"
			[ -n "$settings" ] && jq -r --arg e "$ev" --arg s "$subject" '.hooks[$e][]? | (.matcher // "") as $m | select($m == "" or ($s | test($m))) | .hooks[]?.command' "$settings" >"$d/.cmds" 2>>"$d/event-error"
			if [ ! -s "$d/.cmds" ]; then
				echo "no hook command for $ev in settings '$settings'" >>"$d/event-error"
			else
				while IFS= read -r command; do
					n=$(($(wc -l 2>/dev/null <"$d/handlers" || echo 0) + 1))
					printf '%s' "$payload" | sh -c "$command" >>"$d/event-stdout" 2>"$d/handler-$n.stderr"
					printf '%s\t%s\t%s\n' "$ev" "$?" "$command" >>"$d/handlers"
				done <"$d/.cmds"
			fi
			echo "$ev" >>"$d/events-done"
			;;
		statusline)
			# Runs the --settings file's statusLine command with the JSON on its stdin, as Claude does.
			settings=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--settings" ] && settings=$a
				prev=$a
			done
			command=""
			[ -n "$settings" ] && command=$(jq -r '.statusLine.command // empty' "$settings" 2>>"$d/statusline-error")
			if [ -z "$command" ]; then
				echo "no statusLine command in settings '$settings'" >>"$d/statusline-error"
			else
				printf '%s' "$arg" | sh -c "$command" >>"$d/statusline-stdout" 2>>"$d/statusline-stderr"
				echo "$?" >>"$d/statusline-exit"
			fi
			: >"$d/statusline-done"
			;;
		bell) printf '\a' ;;
		sleep) sleep "$arg" ;;
		print) printf '%s\n' "$arg" ;;
		lines) awk -v n="$arg" 'BEGIN { for (i = 1; i <= n; i++) printf "\033[3%dmline %04d\033[0m\n", i % 6 + 1, i }' ;;
		altscreen) printf '\033[?1049h\033[?1h\033[?2004h\033[2J\033[HALT SCREEN' ;;
		bracketedpaste) printf '\033[?2004h' ;;
		record)
			stty raw -echo <&3 2>/dev/null
			cat -u <&3 >>"$d/stdin" &
			recorder=$!
			: >"$d/recording"
			;;
		copilotbox)
			stty raw -echo <&3 2>/dev/null
			cat -u <&3 | tee -a "$d/stdin" | perl -e '$| = 1; my $rule = "\xe2\x94\x80" x 40; my $t = "";
				sub draw { print "\e[2J\e[H$rule\r\n\xe2\x9d\xaf $t\r\n$rule\r\n / commands" }
				draw(); while (sysread(STDIN, my $b, 4096)) {
					$b =~ s/\e\[[0-9;?]*[ -\/]*[\@-~]//g;
					for (split /(\r)/, $b) { if ($_ eq "\r") { $t = "" } else { $t .= $_ } }
					draw() }' &
			recorder=$!
			: >"$d/recording"
			;;
		wait)
			while [ ! -e "$d/$arg" ]; do sleep 0.1; done
			;;
		menu)
			: >"$d/cues-done"
			exec python3 "$(dirname "$0")/fakemenu.py" "$arg" "$d/stdin" <&3
			;;
		mcp)
			cfg=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--mcp-config" ] && cfg=$a
				prev=$a
			done
			if [ "$me" = codex ]; then
				cfg="$d/.mcp-config"
				codexmcpcfg "$@" >"$cfg"
			fi
			if [ "$me" = copilot ]; then
				cfg="$d/.mcp-config"
				case "$copilotmcp" in
				@*) cp "${copilotmcp#@}" "$cfg" ;;
				*) printf '%s' "$copilotmcp" >"$cfg" ;;
				esac
			fi
			while [ ! -e "$d/$arg" ]; do sleep 0.1; done
			mcpdrive call "$cfg" "$d/$arg" "$d/$arg.reply" </dev/null 2>>"$d/mcp-error" || echo "mcp cue $arg: the MCP call failed" >>"$d/mcp-error"
			;;
		copilotready)
			# A trusted Copilot TUI waiting for its first message: the composer shows and the folder is remembered in the chat home.
			[ -n "$COPILOT_HOME" ] && mkdir -p "$COPILOT_HOME" && { [ -e "$COPILOT_HOME/config.json" ] || printf '%s\n' '{"trustedFolders":["/fake"]}' >"$COPILOT_HOME/config.json"; }
			printf '%s\n' '❯' ' ← open sidebar · Interactive · Manual Approval · / commands · ? help · tab next tab    GPT-5.6 Luna'
			stty raw -echo <&3 2>/dev/null
			;;
		copilotreply)
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "copilotreply cue: no usable --session-id in argv" | tee "$d/reply-error" >&2; exit 1 ;;
			esac
			if [ -z "$COPILOT_HOME" ]; then
				echo "copilotreply cue: COPILOT_HOME is unset" | tee "$d/reply-error" >&2
				exit 1
			fi
			mkdir -p "$COPILOT_HOME" "$d/.copilot-state"
			[ -e "$COPILOT_HOME/config.json" ] || printf '%s\n' '{"trustedFolders":["/fake"]}' >"$COPILOT_HOME/config.json"
			printf '%s' "$sid" >"$d/.copilot-state/sid"
			plugin=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--plugin-dir" ] && plugin=$a
				prev=$a
			done
			# Like the real CLI: the first prompt of a session binds its transcript (sessionStart, source new), and /clear
			# ends the session at once and starts a new one that binds again only at the next prompt.
			cat >"$d/.append" <<'EOF5'
while [ -e "${0%/*}/reply.hold" ]; do sleep 0.05; done
st="$FAKE_STATE"
sid=$(cat "$st/sid")
path="$COPILOT_HOME/session-state/$sid/events.jsonl"
mkdir -p "$(dirname "$path")"
if [ "$(cat "$FAKE_MSG")" = /clear ]; then
  printf '%s\n' '{"type":"session.shutdown","data":{"totalNanoAiu":2500000000,"accountingSnapshot":{"totalPremiumRequestCost":3,"aiCreditsStatus":"complete"},"modelMetrics":{"fake":{"usage":{"inputTokens":150,"outputTokens":30,"cacheReadTokens":100,"cacheWriteTokens":40,"reasoningTokens":0}}}}}' >>"$path"
  k=$(($(cat "$st/clears" 2>/dev/null || echo 0) + 1))
  echo "$k" >"$st/clears"
  printf '00000000-0000-4000-8000-%012d' "$k" >"$st/sid"
  rm -f "$st/bound"
  exit 0
fi
if [ ! -e "$st/bound" ]; then
  # The plugin's own sessionStart hook binds the transcript, as Copilot runs it: camelCase payload on stdin.
  jq -r '.hooks.sessionStart[]? | .bash' "$FAKE_PLUGIN/hooks.json" | while IFS= read -r command; do
    jq -cn --arg s "$sid" --arg c "$(pwd -P)" '{sessionId: $s, timestamp: (now * 1000 | floor), cwd: $c, source: "new", initialPrompt: "x"}' | sh -c "$command" >>"$st/hook-out" 2>&1
  done
  : >"$st/bound"
fi
jq -cn --rawfile t "$FAKE_MSG" --arg r "$FAKE_REPLY" --arg n "$1" '
  {type: "user.message", id: ("fake-user-" + $n), parentId: null, timestamp: (now | todate), data: {content: $t}},
  {type: "assistant.message", id: ("fake-reply-" + $n), parentId: null, timestamp: (now | todate), data: {messageId: ("fake-m-" + $n), content: $r, toolRequests: []}},
  {type: "assistant.turn_end", id: ("fake-end-" + $n), parentId: null, timestamp: (now | todate), data: {turnId: "0"}}' >>"$path"
EOF5
			printf '%s\n' '❯' ' ← open sidebar · Interactive · Manual Approval · / commands · ? help · tab next tab    GPT-5.6 Luna'
			stty raw -echo <&3 2>/dev/null
			: >"$d/cues-done"
			export FAKE_REPLY=$arg FAKE_PLUGIN="$plugin" FAKE_STATE="$d/.copilot-state" FAKE_MSG="$d/.msg" FAKE_APPEND="$d/.append"
			cat -u <&3 | tee -a "$d/stdin" | awk 'BEGIN { RS = "\r" }
				{
					gsub("\033\\[[0-9;?]*[ -/]*[@-~]", ""); gsub(/\033/, "")
					if ($0 == "") next
					n++
					printf "%s", $0 > ENVIRON["FAKE_MSG"]
					close(ENVIRON["FAKE_MSG"])
					system("sh \"$FAKE_APPEND\" " n)
				}'
			exit
			;;
		codexready)
			# A trusted Codex TUI waiting for its first message: the composer shows and the hook's trust entry is in the chat home.
			mkdir -p "$CODEX_HOME"
			grep -qs ':session_start:' "$CODEX_HOME/config.toml" || printf '%s\n' "[hooks.state.\"$CODEX_HOME/config.toml:session_start:0:0\"]" 'trusted_hash = "sha256:fake"' >>"$CODEX_HOME/config.toml"
			printf '%s\n' '› Ask Codex to do anything' '  ← for agents · ? for shortcuts'
			stty raw -echo <&3 2>/dev/null
			;;
		events)
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "events cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			if [ -z "$COPILOT_HOME" ]; then
				echo "events cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2
				exit 1
			fi
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			n=$(($(cat "$d/.events-n" 2>/dev/null || echo 0) + 1))
			echo "$n" >"$d/.events-n"
			jq -cn --arg t "$arg" --arg n "$n" '
			  def line($type; $data): {type: $type, id: ("fake-" + $type + "-" + $n), parentId: null, timestamp: (now | todate), data: $data};
			  line("user.message"; {content: ("Question " + $n)}),
			  line("assistant.message"; {messageId: ("fake-m-" + $n), content: $t, toolRequests: []}),
			  line("assistant.turn_end"; {turnId: "0"})' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			;;
		permission)
			# Copilot only: a bash call that asks permission for <command>, answered as <decisionSource> says
			# (human_response allows, the others as Copilot records them), each event in the recorded shape.
			src=${arg%% *}
			cmd=${arg#"$src" }
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "permission cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "permission cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			n=$(($(cat "$d/.events-n" 2>/dev/null || echo 0) + 1))
			echo "$n" >"$d/.events-n"
			jq -cn --arg c "$cmd" --arg src "$src" --arg n "$n" --arg sid "$sid" '
			  def line($type; $data): {type: $type, id: ("fake-" + $type + "-" + $n), parentId: null, timestamp: (now | todate), data: $data};
			  ("toolu_fake" + $n) as $call | ("req-" + $sid + "-" + $n) as $req |
			  ($c | split(" ")[0]) as $id |
			  line("tool.execution_start"; {toolCallId: $call, toolName: "bash", arguments: {command: $c}}),
			  line("permission.requested"; {requestId: $req, permissionRequest: {kind: "shell", toolCallId: $call, fullCommandText: $c,
			    commands: [{identifier: $id, readOnly: false}], commandSegments: [{identifier: $id, fullCommandText: $c, workingDirectory: env.PWD}],
			    possiblePaths: [], possibleUrls: []}}),
			  line("permission.completed"; {requestId: $req, toolCallId: $call,
			    result: {kind: (if $src == "unattended_fallback" then "denied-no-approval-rule-and-could-not-request-from-user" else "approved" end)},
			    decisionSource: $src})' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			;;
		pending_permission)
			# Copilot only: a bash call still waiting for its permission, also handed to uiserver.py.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "pending_permission cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "pending_permission cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			jq -cn --arg c "$arg" '
			  def line($type; $data): {type: $type, id: ("fake-perm-" + $type), parentId: null, timestamp: (now | todate), data: $data};
			  ($c | split(" ")[0]) as $id |
			  line("tool.execution_start"; {toolCallId: "fake-perm-call", toolName: "bash", arguments: {command: $c}}),
			  line("permission.requested"; {requestId: "fake-perm-request",
			    permissionRequest: {kind: "shell", toolCallId: "fake-perm-call", fullCommandText: $c,
			      commands: [{identifier: $id, readOnly: false}], commandSegments: [{identifier: $id, fullCommandText: $c, workingDirectory: env.PWD, hasUnboundExecutableContent: false}],
			      possiblePaths: [], possibleUrls: [], hasParseErrors: false, hasWriteFileRedirection: false},
			    promptRequest: {kind: "commands", toolCallId: "fake-perm-call", fullCommandText: $c, commandIdentifiers: [$id], canOfferSessionApproval: true}})' >"$d/.permission"
			cat "$d/.permission" >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			tail -n 1 "$d/.permission" >"$d/.permission.last" && mv "$d/.permission.last" "$d/permission.json"
			;;
		ask)
			# Copilot only: a pending ask_user call, <message>|<option>|<option>..., as the recorded oneOf form.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "ask cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "ask cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			jq -cn --arg a "$arg" '
			  ($a | split("|")) as $p
			  | {type: "tool.execution_start", id: "fake-ask", parentId: null, timestamp: (now | todate),
			     data: {toolCallId: "fake-ask-call", toolName: "ask_user", turnId: "0",
			            arguments: {message: $p[0], requestedSchema: {type: "object", required: ["answer"],
			              properties: {answer: {type: "string", title: "Answer", oneOf: ($p[1:] | map({const: ascii_downcase, title: .}))}}}}}}' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			;;
		form)
			# Copilot only: the ask_user call and the ui-server's pending form of one call id, so they cannot drift apart.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "form cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "form cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			printf '%s' "$arg" | jq -e '.toolCallId and .message and .requestedSchema' >/dev/null || { echo "form cue: not {toolCallId, message, requestedSchema} JSON" | tee "$d/events-error" >&2; exit 1; }
			# Copilot's recorded copy of the schema has no top-level type, unlike the one its ui-server holds.
			printf '%s' "$arg" | jq -c '
			  {type: "tool.execution_start", id: ("fake-form-start-" + .toolCallId), parentId: null, timestamp: (now | todate),
			   data: {toolCallId: .toolCallId, toolName: "ask_user", turnId: "0",
			          arguments: {message: .message, requestedSchema: (.requestedSchema | del(.type))}}}' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			printf '%s' "$arg" >"$d/form.json.tmp" && mv "$d/form.json.tmp" "$d/form.json"
			;;
		prompted)
			# Copilot only: the echo of a sent message, one user.message line holding <text>.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "prompted cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "prompted cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			mkdir -p "$COPILOT_HOME/session-state/$sid"
			jq -cn --arg t "$arg" '{type: "user.message", id: ("fake-echo-" + ($t | length | tostring)), parentId: null, timestamp: (now | todate), data: {content: $t}}' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			;;
		completed)
			# Copilot only: the tool.execution_complete lines of the calls named, which end their pending questions.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			case "$sid" in
			"" | */*) echo "completed cue: no usable --session-id in argv" | tee "$d/events-error" >&2; exit 1 ;;
			esac
			[ -n "$COPILOT_HOME" ] || { echo "completed cue: COPILOT_HOME is unset" | tee "$d/events-error" >&2; exit 1; }
			for call in $arg; do
				jq -cn --arg c "$call" '{type: "tool.execution_complete", id: ("fake-done-" + $c), parentId: null, timestamp: (now | todate), data: {toolCallId: $c, success: true}}' >>"$COPILOT_HOME/session-state/$sid/events.jsonl"
			done
			;;
		copilothook)
			# Copilot only: run the hook commands of the plugin's hooks.json for <event> <json>, the payload on stdin,
			# in Copilot's recorded snake_case shape; a matcher is tested against notification_type or toolName.
			ev=${arg%% *}
			payload=${arg#"$ev"}
			plugin=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--plugin-dir" ] && plugin=$a
				prev=$a
			done
			subject=$(printf '%s' "$payload" | jq -r '.notification_type // .toolName // ""' 2>>"$d/event-error")
			# Copilot puts the session id on every hook's payload.
			sid=""
			prev=""
			for a in "$@"; do
				[ "$prev" = "--session-id" ] && sid=$a
				prev=$a
			done
			[ -n "$sid" ] && payload=$(printf '%s' "$payload" | jq -c --arg s "$sid" '.sessionId //= $s' 2>>"$d/event-error")
			: >"$d/.cmds"
			[ -n "$plugin" ] && jq -r --arg e "$ev" --arg s "$subject" '.hooks[$e][]? | (.matcher // "") as $m | select($m == "" or ($s | test($m))) | .bash' "$plugin/hooks.json" >"$d/.cmds" 2>>"$d/event-error"
			if [ ! -s "$d/.cmds" ]; then
				echo "no hook command for $ev in plugin '$plugin'" >>"$d/event-error"
			else
				while IFS= read -r command; do
					printf '%s' "$payload" | sh -c "$command" >>"$d/event-stdout" 2>>"$d/handler-copilot.stderr"
				done <"$d/.cmds"
			fi
			echo "$ev" >>"$d/events-done"
			;;
		interrupted)
			until [ -f "$d/stdin" ] && LC_ALL=C grep -q "$(printf '\033')" "$d/stdin"; do sleep 0.1; done
			raw=$(tm show-options -pqv -t "$pane" @admiral-transcript)
			path=${raw#* * }
			if [ -z "$raw" ] || [ "$path" = "$raw" ]; then
				echo "interrupted cue: no @admiral-transcript on the pane" | tee "$d/interrupted-error" >&2
				exit 1
			fi
			printf '%s\n' '{"type":"user","uuid":"fake-interrupted","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}' >>"$path"
			;;
		toolresult)
			sid=$(claude_sid "$@")
			case "$sid" in
			"" | */*) echo "toolresult cue: no usable --session-id or --resume in argv" | tee "$d/toolresult-error" >&2; exit 1 ;;
			esac
			if [ -z "$CLAUDE_CONFIG_DIR" ]; then
				echo "toolresult cue: CLAUDE_CONFIG_DIR is unset" | tee "$d/toolresult-error" >&2
				exit 1
			fi
			mkdir -p "$CLAUDE_CONFIG_DIR/projects/zz"
			jq -cn --arg r "$arg" '
  {uuid: "fake-tool-call", type: "assistant", timestamp: (now | todate), message: {role: "assistant", content: [{type: "tool_use", id: "fake-tool", name: "Bash", input: {command: "gh pr create"}}]}},
  {uuid: "fake-tool-result", type: "user", timestamp: (now | todate), message: {role: "user", content: [{type: "tool_result", tool_use_id: "fake-tool", content: $r}]}}' >>"$CLAUDE_CONFIG_DIR/projects/zz/$sid.jsonl"
			;;
		reply)
			bad=""
			sid=$(claude_sid "$@")
			case "$sid" in
			"" | */*) bad="reply cue: no usable --session-id or --resume in argv" ;;
			*) [ -n "$CLAUDE_CONFIG_DIR" ] || bad="reply cue: CLAUDE_CONFIG_DIR is unset" ;;
			esac
			if [ -n "$bad" ]; then
				echo "$bad" | tee "$d/reply-error" >&2
				exit 1
			fi
			mkdir -p "$CLAUDE_CONFIG_DIR/projects/zz"
			cat >"$d/.append" <<'EOF3'
while [ -e "${0%/*}/reply.hold" ]; do sleep 0.05; done
jq -cn --rawfile t "$FAKE_MSG" --arg r "$FAKE_REPLY" --arg n "$1" '
  {uuid: ("fake-user-" + $n), type: "user", timestamp: (now | todate), message: {role: "user", content: $t}},
  {uuid: ("fake-reply-" + $n), type: "assistant", timestamp: (now | todate), message: {role: "assistant", content: [{type: "text", text: $r}]}}' >>"$FAKE_TRANSCRIPT"
EOF3
			stty raw -echo <&3 2>/dev/null
			: >"$d/cues-done"
			export FAKE_REPLY=$arg FAKE_TRANSCRIPT="$CLAUDE_CONFIG_DIR/projects/zz/$sid.jsonl" FAKE_MSG="$d/.msg" FAKE_APPEND="$d/.append"
			# awk splits at CR, the byte Enter sends in raw mode; the message goes to a file so jq reads it verbatim.
			cat -u <&3 | tee -a "$d/stdin" | awk 'BEGIN { RS = "\r" }
				{
					gsub("\033\\[[0-9;?]*[ -/]*[@-~]", ""); gsub(/\033/, "")
					if ($0 == "") next
					n++
					printf "%s", $0 > ENVIRON["FAKE_MSG"]
					close(ENVIRON["FAKE_MSG"])
					system("sh \"$FAKE_APPEND\" " n)
				}'
			exit
			;;
		codexreply)
			if [ -z "$CODEX_HOME" ]; then
				echo "codexreply cue: CODEX_HOME is unset" | tee "$d/reply-error" >&2
				exit 1
			fi
			path="$CODEX_HOME/sessions/2026/11/12/rollout-2026-11-12T10-00-00-$sess.jsonl"
			# A trusted hook leaves this entry in the chat home's config.toml; a first turn then binds the transcript, as
			# Codex's SessionStart does, so the option and the rollout appear only when the first message arrives.
			mkdir -p "$CODEX_HOME"
			grep -qs ':session_start:' "$CODEX_HOME/config.toml" || printf '%s\n' "[hooks.state.\"$CODEX_HOME/config.toml:session_start:0:0\"]" 'trusted_hash = "sha256:fake"' >>"$CODEX_HOME/config.toml"
			cat >"$d/.append" <<'EOF4'
while [ -e "${0%/*}/reply.hold" ]; do sleep 0.05; done
if [ "$1" = 1 ]; then
  mkdir -p "$(dirname "$FAKE_TRANSCRIPT")"
  printf '%s\n' '{"timestamp":"2026-11-12T10:00:00.000Z","ordinal":0,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":500,"cached_input_tokens":200,"cache_write_input_tokens":0,"output_tokens":60,"reasoning_output_tokens":20,"total_tokens":560}}}}' >>"$FAKE_TRANSCRIPT"
  tmux -S "$FAKE_SOCK" set -p -t "$FAKE_PANE" @admiral-transcript "1700000000000000000 startup $FAKE_TRANSCRIPT"
fi
jq -cn --rawfile t "$FAKE_MSG" --arg r "$FAKE_REPLY" --argjson n "$1" '
  {timestamp: (now | todate), ordinal: ($n * 2 + 1), type: "event_msg", payload: {type: "item_completed", item: {type: "UserMessage", id: ("fake-user-" + ($n | tostring)), content: [{text: $t}]}}},
  {timestamp: (now | todate), ordinal: ($n * 2 + 2), type: "event_msg", payload: {type: "item_completed", item: {type: "AgentMessage", id: ("fake-reply-" + ($n | tostring)), content: [{text: $r}]}}}' >>"$FAKE_TRANSCRIPT"
EOF4
			printf '%s\n' '› Ask Codex to do anything' '  ← for agents · ? for shortcuts'
			stty raw -echo <&3 2>/dev/null
			: >"$d/cues-done"
			export FAKE_SOCK="$sock" FAKE_PANE="$pane" FAKE_REPLY=$arg FAKE_TRANSCRIPT="$path" FAKE_MSG="$d/.msg" FAKE_APPEND="$d/.append"
			cat -u <&3 | tee -a "$d/stdin" | awk 'BEGIN { RS = "\r" }
				{
					gsub("\033\\[[0-9;?]*[ -/]*[@-~]", ""); gsub(/\033/, "")
					if ($0 == "") next
					n++
					printf "%s", $0 > ENVIRON["FAKE_MSG"]
					close(ENVIRON["FAKE_MSG"])
					system("sh \"$FAKE_APPEND\" " n)
				}'
			exit
			;;
		usage)
			raw=$(tm show-options -pqv -t "$pane" @admiral-transcript)
			case "$me" in
			codex)
				# Admiral counts a rollout only when its name carries a thread id and its first line names the ship's directory.
				thread=$(printf '00000000-0000-4000-8000-%012d' "$(printf %s "$sess" | cksum | cut -d' ' -f1)")
				path="${CODEX_HOME:-$HOME/.codex}/sessions/2026/11/11/rollout-2026-11-11T15-22-11-$thread.jsonl"
				mkdir -p "$(dirname "$path")"
				[ -s "$path" ] || printf '{"type":"session_meta","payload":{"id":"%s","cwd":"%s","timestamp":"2026-11-11T20:20:00.000Z"}}\n' "$thread" "$(pwd -P)" >>"$path"
				printf '%s\n' '{"timestamp":"2026-11-11T20:20:00.000Z","ordinal":1,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":500,"cached_input_tokens":200,"cache_write_input_tokens":0,"output_tokens":60,"reasoning_output_tokens":20,"total_tokens":560}}}}' >>"$path"
				tm set -p -t "$pane" @admiral-transcript "1700000000000000000 startup $path"
				;;
			*)
				path=${raw#* * }
				if [ -z "$raw" ] || [ "$path" = "$raw" ]; then
					echo "usage cue: no @admiral-transcript on the pane" | tee "$d/usage-error" >&2
					exit 1
				fi
				mkdir -p "$(dirname "$path")"
				if [ "$me" = claude ]; then
					printf '%s\n' '{"type":"cost-state","totalCostUSD":0.25,"modelUsage":{"claude-fake":{"inputTokens":100,"outputTokens":50,"thinkingTokens":10,"cacheReadInputTokens":300,"cacheCreationInputTokens":40}}}' >>"$path"
				else
					printf '%s\n' '{"type":"session.shutdown","data":{"totalNanoAiu":2500000000,"accountingSnapshot":{"totalPremiumRequestCost":3,"aiCreditsStatus":"complete"},"modelMetrics":{"fake":{"usage":{"inputTokens":150,"outputTokens":30,"cacheReadTokens":100,"cacheWriteTokens":40,"reasoningTokens":0}}}}}' >>"$path"
				fi
				;;
			esac
			;;
		sh)
			# stdin is the cue file here, so the command gets none; it runs with the pane's own environment.
			FAKE_CUE_DIR=$d sh -c "$arg" </dev/null >"$d/sh-out" 2>&1
			echo $? >"$d/sh-status"
			: >"$d/sh-done"
			;;
		exit)
			: >"$d/cues-done"
			exit "$arg"
			;;
		esac
	done <"$FAKE_CUE"
fi
stty raw -echo 2>/dev/null
: >"$d/cues-done"
# After a `record` cue the recorder already runs; stay as long as it does.
if [ -n "$recorder" ]; then
	wait "$recorder"
	exit
fi
exec cat -u >"$d/stdin"
