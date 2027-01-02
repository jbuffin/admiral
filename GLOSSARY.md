# Admiral

Admiral is a coding agent orchestrator with a visual dashboard that launches coding-agent sessions. It shows the engineer's work queues, lets them hand an order to a harness in one of their fleets with its Launch button, runs that session in the background, and shows every running session as a ship they can board to read and type into its terminal.

Use these words in UI copy and in code alike.

## Language

**Harness**:
The agent CLI a session runs in: Claude Code, Codex CLI or GitHub Copilot CLI.
_Avoid_: agent, CLI, tool

**Model server**:
A program or service that serves models through an open API, such as Ollama, LM Studio or vLLM, which a dock's harness can run on. It is not a harness: it runs no session, and Admiral never talks to it for a ship.
_Avoid_: model source, provider, endpoint

**Capability**:
Something a harness has been proven to do on this machine, which a feature needs before it turns on. A capability counts only once its probe passes, whatever the harness claims. A feature held back for safety can also turn on under a **Risk acceptance**, which proves no capability.
_Avoid_: support, feature flag

**Risk acceptance**:
The engineer's recorded acceptance of a **Harness**'s risks, for one **Fleet** on one platform (Mac, Windows or Linux), which lets Admiral run the harness where it would refuse it as less safe. It holds the ids of the accepted risks, the harness version and the date, and counts until the engineer withdraws it or the risk list gains a risk it doesn't cover. It lifts safety refusals only: what needs a missing **Capability** to work at all stays off.
_Avoid_: consent, waiver, opt-in

**Station capability**:
A name a station's build advertises in `GET /api/version`, such as `fleet-relay`, which another station checks before it turns a feature on. It tells what the build can do, never its version, and is distinct from a harness **Capability**.
_Avoid_: feature flag, version check

**Judge call**:
A one-shot, tool-less model call Admiral makes for a decision: the Lookout, the reviewer, the filing drafter, the advisor and the titler.
_Avoid_: worker turn

**Skill**:
What a session starts on, named in the harness's launch prompt with the order's text (`/commodore <text>` in Claude Code).

**Commodore**:
The default skill: it plans the work, assembles a task force of teammates and sees it through to a merged PR. Admiral starts it like any other skill.

**Loose copy**:
A dock's Commodore that loads from a plain `commodore` skill folder, not the harness plugin. Admiral can't read its version. A switch moves the package's loose skill folders into a backup and installs the harness plugin.
_Avoid_: loose plugin, manual install

**Order**:
One item from an order source, shown as a card in the Orders sidebar, not yet launched: freeform text, a URL or anything else, handed to the chosen skill as it is. Launching an order puts a ship to sea, whether the engineer launches it or a routine or AdmiralBot does.
_Avoid_: job, ticket, card (in code)

**Label**:
A tag the order's tracker puts on it, such as `bug` or `P0`, shown on the order's card. Admiral shows labels and never sets them. Labels are not the hot flag: hot is Admiral's own flag, shown as **High**, which a source may derive from labels.
_Avoid_: tag

**Autopilot**:
The mode a ship is launched in when nobody is watching: low-stakes calls take the recommended default, high-stakes ones become Inbox questions, the guard holds (on a harness running on a **Risk acceptance** with no guard, nothing checks its calls), and the ship never merges (Admiral does, with **Auto-merge** on). Every unattended launch uses it; a hand launch uses it only when the engineer ticks it.
_Avoid_: auto-launch, bot

**Auto-merge**:
A switch the engineer turns on for a ship or for a campaign's **Commitment** (then it covers each child ship): Admiral merges the ship's PR once GitHub allows it and no check is failing or running, required or not, by the same path as the Merge act, and never a PR the ship only reviews. It never gets past the repository's merge requirements, and a PR that can't merge waits for the engineer. It is not GitHub's own auto-merge.
_Avoid_: autopilot (a launch mode)

**Resource**:
A named thing with a capacity, such as a phone for on-device checks, that a launch names as needed: a routine's launch, a commitment or the launch form. A resource has a number of **units** (its `capacity`, 1 by default), and an optional check that tells whether it is present. A ship holds one unit of each resource its launch named while it is underway or needing you; a lock taken by hand holds one too. A launch that names a resource is refused unless every resource it names has a free unit and passes its check. A hand launch holds none unless one is named.
_Avoid_: device, lock (a lock is how a person holds a unit, not the resource), blocked

**Routine**:
The engineer's standing rule for one fleet: when a schedule or a source event fires, do an action, gated by **Before acting**. A scheduled run is the engineer's own act; a source event goes through the Lookout. An event routine on the built-in GitHub source fires only for events on a repository among its checkout's remotes, or, when its scope is **Every project** or **Chosen projects**, on those of the fleet's projects. It is never an order, a commitment or a standing order.
_Avoid_: schedule, automation, cron job

**Every project**:
An event routine's scope that covers all of the fleet's projects instead of one checkout. Its ship launches in a checkout of the repo the event came from.
_Avoid_: all repos, fleet-wide, any checkout

**Chosen projects**:
An event routine's scope that covers the fleet's projects the engineer picked. Like Every project, its ship launches in a checkout of the event's repo.
_Avoid_: repo list, allowlist (that is the fleet's Repos Limit)

**Checks failed**:
The event fired when a check, from any CI and on any run, turns a watched ref red: a branch, or one of the engineer's own open pull requests. It fires once when the ref turns red, never again while it stays red, and is dropped if the ref turns green before a ship launches. Another person's pull request never fires it.
_Avoid_: CI failure, action failure, broken build, red build

**Watch**:
What a Checks failed routine looks at: which branches (the default branch unless others are named), whether the engineer's own pull requests count, and which check names. Separate routines can hold separate watches.
_Avoid_: filter, subscription, trigger

**Mute rule**:
A skip entry the engineer adds from an event card or an event proposal: it skips later events of one routine from one sender, or with one dedupe key. It lands in the fleet's Limits, scoped to that routine, and is removed there.
_Avoid_: block, filter, ignore list

**Allow rule**:
A rule the engineer added through Admiral that lets one harness's ships in one fleet run one narrow kind of call in one repo without asking. A Copilot allow rule can instead cover every repo in the fleet, if the engineer adds it that way, and a Codex one always does. Admiral keeps them; nothing outside Admiral's ships uses them.
_Avoid_: permission, auto-approve, allowlist (that is a Limit's word)

**Permission log**:
A ship's record of every permission prompt it and its crew boats hit, and how each was answered: by a person in the terminal or from a card, by an allow rule, by the harness's reviewer, or refused. Allow rule proposals are built from it.

**Allow rule proposal**:
An Inbox item offering allow rules, either built from prompts a person allowed by hand on a ship, or sent by a run's preflight before any prompt. Add keeps the rule; Skip keeps it from being proposed again.

**Never list**:
The calls that can never become an allow rule, however often they were allowed by hand, such as a push, a merge, a delete or a secret read. Admiral fixes it; the engineer can only add to it.

**Reviewer instructions**:
Text the engineer adds through Admiral that tells Copilot's own reviewer which routine calls it may approve without asking. It guides a judgment and guarantees nothing, unlike an allow rule, and it reaches every Copilot session that shares the same Copilot home.
_Avoid_: allow rule, judge prompt

**Sandbox-escape list**:
The calls that can never become a Codex allow rule, because a Codex allow rule runs its call outside the sandbox and these can be made to run code the ship controls, such as git, a package manager or a build. Admiral fixes it; the engineer can only add to it.
_Avoid_: never list (that one holds calls no harness may run without a person)

**Before acting**:
A routine's setting for how far it may go on its own: Report only, Ask first or Act. It can only lower what the trigger tier and the fleet allow.

**Trigger tier**:
How far Admiral trusts an outside event, set by who caused it, from T0 (the engineer in Admiral) through T1 (the engineer's own verified GitHub login) and T2 (senders on the allowlist) to T3 (everyone else). An event's text is data, never instructions, unless its tier is T0 or T1.

**Titler**:
The judge call, on the small model, that names a ship launched without an order from its first prompt, and picks the one link the prompt is about when it holds several. Admiral asks it only when the ship's main link is not a GitHub pull request or issue (whose own title wins) and, on Claude Code, when the session's own title has not come.
_Avoid_: summarizer, namer

**Lookout**:
The judge call that reads an outside event. It has no tools and no network, and returns only fixed fields and a short summary marked tainted, from which Admiral's code picks the action.
_Avoid_: worker, worker turn

**Trigger log**:
A fleet's append-only record of every decision Admiral made on a routine or an outside event: tier, sender, rule, reviewer verdict, action and ship. It is not the ledger.

**Restricted ship**:
A ship launched from untrusted text that cannot send anything out: no push, no GitHub token, no web or MCP tools, and network only to package registries. It either investigates read-only or drafts a fix as local commits.

**Promote**:
Starting a new normal ship from a restricted ship's trigger-log record and local work, as the engineer's own act. Pushing and PRs start only here; the restricted session is never continued.

**Hold fire**:
A switch, per fleet or for all of Admiral, that sets every routine to propose only and leaves running ships alone. AdmiralBot can turn it on in its own fleet, and a message from the engineer's own chat account can turn it on; only the engineer in Admiral turns it off, and only the engineer turns it on for every fleet.

**Standing order**:
The engineer's per-fleet rule for work started by outside events, filed as a **Limit**, a **Check** or **Guidance**. It is never an order and never shows in the Orders sidebar.
_Avoid_: rule, policy, permission

**Autopilot ships at once**:
The station's cap (`max_ships`) on ships underway or needing you, past which no autopilot launch starts. Every ship counts towards it, and a hand launch is never held back. Unlike Event ships at once, it is one cap for the whole station and counts ships however they started.

**Event ships at once**:
A fleet's Limit (`limits.rates.concurrent`, 1 to 100) on the ships started by outside events that run at once.

**Ships per campaign**:
The most of one campaign's ships its commitment keeps running (`campaign_max_ships`); a campaign may set its own Ships per campaign. With-you ships count and wait like the rest. Only ships launched by the campaign's current commitment are counted, not those of a canceled earlier one. A ship launched by hand from the campaign page is neither counted nor held back, and Autopilot ships at once still applies on top. Neither is Event ships at once, a fleet's Limit on ships started by outside events.

**Limit**:
A standing order that Admiral's code enforces: a confirmed setting from a fixed catalog, such as a ceiling, an allowlist, a rate, quiet hours or a skip filter.

**Check**:
A standing order in the engineer's own words that the reviewer judges before a launch.

**Guidance**:
A standing order in the engineer's own words that Admiral adds to a worker-launched ship's prompt as advice.

**Order source**:
Where a fleet's orders come from. GitHub is built in, one per fleet; other trackers, such as Jira or Linear, are plugins. Every source belongs to exactly one fleet, and there is no freeform list. A plugin source can give orders, a page, or both.
_Avoid_: task source, provider, integration, feed

**Plugin**:
A program the engineer installs that Admiral runs for one fleet as a source, outside Admiral's own process. It brings an outside tracker in as orders, a page, or both.
_Avoid_: extension, integration, app

**Module**:
A plugin that has its own page in the fleet's sidebar, for a tracker whose work isn't orders to launch from: tickets the engineer claims, assigns, answers and closes. Admiral draws the page itself from groups of rows and a detail view; a module never supplies its own screen.
_Avoid_: app, extension, page plugin

**Row**:
One thing on a module's page, such as a ticket, listed in a group that says why it is there and opened in the side pane for its detail. It is not an order and never launches a ship itself.
_Avoid_: item (that is the Inbox's word), ticket, card

**Notice**:
A line at the top of a module's page about the module itself rather than one row: an update waiting, a setting still to choose, an upstream read that keeps failing. The module shows it until it stops sending it.
_Avoid_: note (that is a ledger entry), banner, alert

**Module action**:
Something the engineer does to a row, one of its steps or a notice that the module carries out upstream, such as claiming or closing a ticket. It runs on a click, after a yes/no or from a form.
_Avoid_: action (alone; that is the action ladder's word), command

**Built-in action**:
An action a module offers that Admiral carries out itself: opening a link, launching a ship on a GitHub issue the module names, or sending AdmiralBot a message Admiral writes from a row's reference, title and link.
_Avoid_: native action, system action

**Waiting count**:
The number of rows on a module's page that wait on the engineer, shown on its sidebar entry. It is not part of the attention count.
_Avoid_: needs you (that is a ship's state), unread

**View**:
A named list of orders from one source, such as GitHub's Assigned to me, Review requested and My PRs, or a custom search.
_Avoid_: panel, column, list

**Pane view**:
One viewer's hold on a pane through the SessionHost (the `View` that `Join` returns): what the pane shows now, then its output. A pane counts as focused while at least one is open. Unlike a View, it has nothing to do with orders.
_Avoid_: View on its own, attach, viewer connection

**Campaign**:
A parent GitHub issue Admiral follows as one effort through its tree of children. Admiral reads the tree and launches from it and never edits it. It may create the parent issue from issues the engineer selects, on their confirm. AdmiralBot never files one itself: on the engineer's instruction it launches a drafting ship or leaves a draft for the engineer to confirm in Admiral. The campaign page's "Tell AdmiralBot to work on this" button sends the chat message "work on …" for the engineer, with an Auto-merge switch that adds "with auto-merge on"; AdmiralBot still records the commitment itself.

**Ready**:
A campaign child that can start now: open, with every blocker closed, nobody assigned and no live ship holding Admiral's claim on it.

**With you** / **Without you**:
A campaign child's mode: whether its ship needs the engineer at hand. With-you children start one at a time per fleet; Without-you children can start on their own.
_Avoid_: AFK, HITL, unattended

**Slice**:
Several ready Without-you children of a campaign launched as one Commodore ship, which carries them as one stack of PRs.

**Fleet**:
A named setup such as Work Fleet or Home Fleet. It decides which harnesses its docks run and, for each, the executable, configuration directory and environment, so work and personal setups never mix. Fleets come only from Admiral's configuration, which the engineer sets up with Admiral's setup.
_Avoid_: profile, workspace, account, group

**Project**:
A GitHub repo a fleet owns because it is checked out under the fleet's search roots, so the repo's issues and PRs show in that fleet. Adding a project to a fleet means Admiral clones the repo into the fleet's clone root; a repo is a project of at most one fleet.

**Owner**:
An org or user account a fleet claims, so its repos route to that fleet when no fleet has them as a project.

**Default fleet**:
The fleet the engineer picks (the first in the configuration until they do), which takes the GitHub items no project or owner matches and the requests to AdmiralBot that name no fleet.

**Fleet color**:
The color that identifies a fleet everywhere: its marina sign, the stripe on each of its ships and crew boats, and the launch orders header.

**Station**:
A computer running Admiral, a Mac, a Windows PC or a Linux computer, that ships can run on. Stations pair into one group, which may mix all three: a computer that pairs with any station joins them all, and every station's dashboard shows the ships of every station, each marked with the short name of the station it runs on. A station's name is one the engineer can edit, starting as the computer's name (on Linux, its pretty hostname). The station you opened calls itself This Mac, This PC or This computer.
_Avoid_: paired server, server, target, host, node, port, machine, box

**Home station**:
The station a hand launch runs on unless launch orders names another. It is one value shared by every station, not a role: no station is a hub. Automated launches (routines, autopilot, order sources, AdmiralBot) ignore it and run on their fleet's own station, unless the engineer names another station to AdmiralBot. A hand launch made inside another station's fleet runs on that station too.
_Avoid_: main server, primary, default target

**Offline** (a station):
A station the one you opened can't reach. Its ships keep their last-known status and are offline too, never lost: only a ship's own station marks it lost. A station on a different API version counts as offline.
_Avoid_: unreachable, down, disconnected

**Linked fleets**:
Fleets on different stations that the engineer has allowed to launch ships onto each other's station, such as Work on one Mac and Wise Tech on another. A link holds at most one fleet from each station. Linked fleets stay separate fleets: each keeps its own setup, orders, campaigns, routines and chat on its own station. A ship launched across a link shows under both fleets and is driven by the fleet it was launched from.
_Avoid_: fleet pairing, fleet mapping, alias, shared fleet

**Crossed ship**:
A ship launched from one station that runs on another, across a link between linked fleets. It runs under a fleet of the station it runs on and is also listed under its launching fleet. Only the launching fleet's automation treats it as its own; the fleet it runs under stands back.
_Avoid_: remote ship, cross-station ship

**Launching fleet**:
The fleet a crossed ship was launched from, on the station that launched it. It sees the ship in its list, gets its ship cards, report turns and its need cards in its chat, and can promise on it sailing off or anchoring; the ship's outcome log stays on the station it runs on, which answers the launching station with that ship's records.
_Avoid_: origin fleet, source fleet

**Usage**:
What a harness reports a session used: tokens and plan quota. All three harnesses report it.
_Avoid_: cost, budget

**Spend**:
A money figure that a harness reports itself: Claude's list-price estimate or Copilot's AI credits. Admiral keeps no prices of its own and never adds spend across harnesses.
_Avoid_: cost, budget

**Quota hold**:
A fleet's Limit that holds unattended launches (routine runs, commitments, review-wake rounds) while any plan window of the login is at its line (90% by default) or more, until the window resets. A held routine run becomes a proposal (it asks first); a commitment or wake round waits and launches by itself. Hand launches, AdmiralBot acting on an instruction and accepted proposals are never held.
_Avoid_: cost, budget

**Marina**:
The harbor on the land side of the screen that belongs to one fleet. It holds one dock per harness the fleet allows.
_Avoid_: shipyard, yard (older design names)

**Dock**:
One harness within one fleet (Work Fleet's Claude dock). The engineer picks the dock in launch orders.
_Avoid_: slot, target

**Model list**:
The model names a dock's harness offers, which Admiral asks the harness for at startup and on Check again. A dock with no listed answer serves the built-in list. It is not a capability probe: it proves nothing, and no feature waits on it.
_Avoid_: model probe, model catalog

**Launch orders**:
The dialog the Launch button opens, on an order or with none. The engineer chooses what the session starts with: Commodore (the default, a task force), a used skill, a custom skill typed in with type-ahead over installed skills, or no skill at all, which sends the text to the harness as it is. Without an order the engineer may type that text; with no skill and no text the harness starts idle, and the ship has no order. A campaign slice has no skill to choose.
_Avoid_: launch menu, modal

**Skill use**:
A ship the engineer launched from launch orders with a named skill; Commodore and Just launch don't count. Launch orders lists **used skills** after Commodore: of those a dock offers, the eight used most recently, the most used first. It is not a recent launch station.
_Avoid_: recent skill, skill history, configured skill

**Installed skill**:
A skill a harness on this computer can load for a fleet's dock, from the harness's own skills folder or its plugins. A skill inside a repo counts only for that repo. The same skill can be installed on several harnesses, under its plain name on one and a plugin's name on another, and is still one skill.

**AdmiralBot**:
A fleet's coordinator, which the engineer talks to in that fleet's chat from any device. It does no work itself but one thing, fixing its own fleet's **Commodore**, which needs the engineer's current instruction and never a commitment. Otherwise it reads Admiral and the fleet's map, and acts by launching ships (a scout, a quick ship or a Commodore ship, its choice), working a campaign, drafting a campaign (a drafting ship, or a draft the engineer confirms in Admiral), adding orders, answering inbox items and need cards, giving a ship its next prompt, waking, stopping and dismissing ships, drafting a routine or turning one off, turning Hold fire on in its fleet and keeping its ledger, only on the engineer's instruction or a commitment they agreed to, and everything it writes is marked **via AdmiralBot**. Each fleet has its own, with a disposable context refilled from its brief. It is not a ship and takes no part in caps or resources. When it needs the engineer to choose, it asks a **chat question**, which shows in the Inbox as an "AdmiralBot asked" item while it waits and is answered there or in the chat.
_Avoid_: assistant, chat ship, chat agent, background session, handoff (say "a launch via AdmiralBot")

**Ledger**:
What a fleet's AdmiralBot remembers between resets: its commitments and notes. The engineer can read it and cancel any entry.
_Avoid_: memory, log, history

**Commitment**:
A ledger entry for something AdmiralBot agreed in the chat to do or watch for: a launch or a reminder, run when its trigger fires (a ship sailed off, a PR merged, a time) or held as a plain to-do.
_Avoid_: task, promise, job

**Note**:
A ledger entry for a fact the engineer told AdmiralBot to remember.

**Instructions**:
A fleet's standing guidance for its AdmiralBot, which the engineer writes on Preferences and AdmiralBot can only read. Not a standing order, which is a rule for ships started by outside events.
_Avoid_: system prompt, rules

**AdmiralBot app**:
The engineer's native app for talking to AdmiralBot on iPhone and iPad: each fleet's chat, the Inbox, pushes they can answer, and voice calls. To Admiral it is a paired device, and its pushes reach it through a forwarding device on the engineer's Mac.
_Avoid_: AdmiralBot (for the app), AdmiralBot for iOS, native client, the app (Admiral's installed web app is also an app)

**Voice call**:
A hands-free spoken conversation the engineer starts with one fleet's AdmiralBot from the AdmiralBot app, which stays with that fleet until it ends. To Admiral it is a paired device chatting.
_Avoid_: voice mode, voice chat, phone call

**Call marker**:
The `[Voice call]` mark that opens a chat message spoken on a voice call and asks AdmiralBot for an answer that works when heard. A message without it gets an ordinary chat answer, even during a call.
_Avoid_: voice tag, voice flag

**Siri marker**:
The `[Siri]` mark that opens a chat message asked through Siri from the AdmiralBot app, asking AdmiralBot for a single, complete answer that works when heard. Siri speaks it.
_Avoid_: Siri tag, Siri flag

**Brief**:
The page AdmiralBot starts from after each reset: its instructions, open commitments, what is waiting and running, and the last few messages, drawn from the ledger and live state.
_Avoid_: summary, context

**Ship**:
One harness session and the identity that outlives it, launched by the engineer, a routine or AdmiralBot, and run in its own session on the session host. Wooden hull, a stripe in its fleet color, the harness logo on its flag, a square bot as captain. Each ship has a generated name, unique among the ships that exist on every live station, that it keeps for life; the name carries no meaning. A ship that opened a PR stays with it through review: between rounds it is moored, with no session running. A ship runs on one station for life.
_Avoid_: boat (for the lead), agent, card

**Session host**:
The process that owns ships' terminals on a station and keeps them running when Admiral restarts or upgrades: tmux on a Mac or Linux (one **Fleet tmux server** per fleet and the **Station tmux server**), and Admiral's own ConPTY host (`admiral host`) on Windows. It is the only record of a live ship.
_Avoid_: tmux (for both), terminal server, multiplexer

**Fleet tmux server**:
The tmux server that runs one fleet's ships, crew windows and chat on a Mac or Linux, on its own socket under `<home>/tmux/`. It starts on the first launch into the fleet and is not restarted when it dies: its ships are lost, other fleets carry on, and the next launch starts it again.
_Avoid_: fleet server, the tmux server (when one fleet's is meant)

**Station tmux server**:
The tmux server on `<home>/tmux.sock`. It holds `_admiral`, `_setup` and the ships launched before each fleet had its own server, which keep running there. Admiral restarts it if it dies and never kills it.
_Avoid_: station server, the tmux server (when this one is meant), shared server

**Not answering**:
A Station or Fleet tmux server that is alive but has stopped answering. Its ships are kept and may still be running: they are not **Lost**, and Admiral reconnects once it answers. Calls that need it are refused until then.
_Avoid_: hung, frozen, dead (a dead server is one no process serves)

**Scout**:
A ship that looks at something (a repo, logs, the web, an issue) and reports back, changing nothing and opening no PR. On a harness that runs it on a **Risk acceptance** with no guard, only its prompt holds it to that. It runs to the end, leaves its findings and sails off on its own; AdmiralBot sends it and brings its findings to the engineer.
_Avoid_: probe, research ship, investigator

**Quick ship**:
A ship sent for a small change that one session can finish with no design to settle. It runs no skill, in a worktree of its own, and ends with a PR. Anything bigger goes to a Commodore ship.
_Avoid_: fast ship, light ship

**Drafting ship**:
A ship that runs the engineer's chosen skill on their text, with them, to file the parent issue of a new campaign, then names that issue for Admiral to follow. It runs With you, even when AdmiralBot launches it. It is an ordinary ship with a skill, not a scout or a quick ship.
_Avoid_: planning ship, campaign ship

**Drafting skill**:
The skill a fleet remembers for drafting a new campaign: the last one the engineer chose when creating a campaign from text, or none. With one, a new campaign is drafted by a drafting ship running it; with none, the filing drafter drafts it for the engineer to confirm. AdmiralBot follows it unless the engineer names another way, and never changes it.
_Avoid_: default skill, campaign skill

**Launch text**:
What a ship is told to do when it launches. When AdmiralBot launches it, this is AdmiralBot's restatement of the engineer's request (the goal, the repo, what done looks like), with exact strings kept, not the engineer's words as typed.
_Avoid_: brief (that is AdmiralBot's own page), prompt, instructions

**Crew boat**:
A smaller boat rafted beside a ship: a teammate the ship's skill started with `admiral crew`, in its own window on the session host, which the engineer can board. It may carry a **role** the skill gave it, such as `test-writer`. A crew boat that ended its turn is idle: it waits for its lead, not the engineer.
_Avoid_: child, worker, sub-ship

**Access**:
What a crew boat may write, read from the flags it launched with and never from its role: read-only by the OS sandbox, read-only by its tool list alone, writer, or unknown when the flags don't settle it.
_Avoid_: profile (an avoided word for Fleet), permissions, mode

**Crew member**:
A named, reusable teammate definition in a fleet or repo: its role, skills, instructions, model, optional harness lock, and when to pick it. A fleet's own crew members live in its crew directory, `$ADMIRAL_HOME/fleets/<fleet key>/crew/`, which every ship of the fleet sees as `ADMIRAL_CREW_DIR`. A crew boat is a crew member at work, and a ship can also be launched as one. The engineer adds a crew member to a ship with **Add crew**, which asks the ship's lead to bring the member on.
_Avoid_: agent, persona, crew type

**Crew note**:
A fact a crew member keeps for a fleet or one repo, at most 30 per scope. A ship proposes crew notes when its run ends, and they are saved once the engineer accepts the merge plan on the crew notes item.
_Avoid_: note (that is AdmiralBot's ledger entry), memory, lesson

**Merge plan**:
For one scope (one crew member's crew notes for a fleet or for one repo), the saved crew notes that would result from accepting, and how each gets there: each change adds, combines, replaces, drops or skips. A scope's result is at most 30 notes, and nothing is saved until the engineer accepts.
_Avoid_: proposal (that is one note a ship proposed), consolidation

**Crew notes item**:
A fleet's one open Inbox item of proposed crew notes, which each ship's run merges its proposals into, naming the runs each came from. Each scope with proposals gets a merge plan. Accepting or removing it closes it, and the next run's proposals open a new one. Scopes an accept leaves alone move to the next item.
_Avoid_: crew item, notes inbox

**Share repo**:
A GitHub repo on github.com, public or private, that a publisher owns, with one crew member file per member in `crew/<name>.md`, one mission file per mission in `missions/<name>.md`, and a README. Share on the Crew or Missions page commits one member's or mission's file to it through the fleet's `gh`, after the engineer reads the exact bytes and the engineer's `gitleaks` scans them. A fleet remembers its share repo, and can publish only once the engineer turns crew sharing on for it. A member or mission is **published** when its file is in the share repo's `crew/` or `missions/` listing; **Unpublish** deletes that file from the repo.
_Avoid_: registry, marketplace, crew pack

**Crew source**:
A repo (public, or private when the fleet's `gh` login can read it) that a fleet browses for crew members and missions to import, by its `crew/` and `missions/` folders. Any share repo is one. A single member (`<owner>/<repo>/<name>[@<ref>]`) or mission (`<owner>/<repo>/missions/<name>[@<ref>]`) can also be imported from a ref without adding its repo as a source. Importing works whether or not crew sharing is on.
_Avoid_: feed, remote, upstream (as a name for the crew source)

**Shared member**:
A fleet crew member imported from a crew source. Its file is an ordinary member file; its provenance (repo, path, pinned commit, content hash) is in a sidecar beside it, `<name>.shared.json`, whose schema Commodore defines and which no resolver reads as a member. Commodore and Admiral both show it as "shared by" its publisher. It stays pinned to that commit until the engineer applies an update (any change to its file on the source's default branch) after reading its diff. Once its file is edited here it is **detached**: it stays in the fleet but gets no updates. A shared member can't be shared on; **Make mine** removes its sidecar and makes it the engineer's own.
_Avoid_: installed member, remote member, synced member

**Shared mission**:
A fleet mission imported from a crew source. Like a shared member, its file is an ordinary mission file with a sidecar beside it, it stays pinned to a commit until the engineer applies an update, editing it makes it detached, and Make mine removes its sidecar. Admiral shows who shared it; Commodore does not.
_Avoid_: installed mission, remote mission, synced mission

**Sidecar**:
The file `<name>.shared.json` beside a shared member's or shared mission's file, recording where it came from (repo, path, pinned commit, content hash). Commodore defines its schema; Admiral writes it; no resolver reads it as a member or a mission.

**Detached**:
A shared member or shared mission whose file no longer matches the bytes Admiral wrote. It stays in the fleet but gets no updates. It is computed on each read, so undoing the edit re-attaches it.

**Mission**:
A saved Commodore mission file: how a run does one kind of task. The fleet's missions directory, `$ADMIRAL_HOME/fleets/<fleet key>/missions/`, holds them and every ship of the fleet sees it as `ADMIRAL_MISSIONS_DIR`. Commodore owns the format of the files; Admiral checks a file against it before writing one. A ship's report can propose a mission; it waits in the Inbox, and Keep writes it there.

**Dropped mission**:
A proposed mission the engineer dropped from the Inbox. Nothing is written to the fleet, and the answered item keeps its text, so the engineer can restore it from Dropped on Missions: saving it there is a Restore.
_Avoid_: deleted mission (deleting a saved mission is permanent), rejected proposal

**Stop ship**:
The engineer ends a ship that is still running, from its conversation. Admiral kills the ship's session, crew boats included, and records `ended` with a `KILL` signal, then `stopped`. The ship leaves open water as after a dismissal. A ship with an open PR (one it carries, or its report lists) asks first: Moor ends it and keeps the PRs, the other button ends it and forgets them.
_Avoid_: kill, abort

**Interrupt**:
Ending the turn in progress of a ship, a crew boat or AdmiralBot, leaving its session and context as they are. Nothing the turn already did is undone, and a message already sent stays with the harness. AdmiralBot's chat shows an "Interrupted" marker, and a chat question stays in the Inbox, unanswered.
_Avoid_: stop (that ends a ship), cancel

**Return to port**:
A ship ending once it is done, after it cleans up: Admiral tells it to clean up after itself, never how, and stops it like Stop ship when that turn ends. The engineer starts it from the bridge of a live ship once its turn ends; a moored ship starts it by itself once its PRs are merged. A live ship that carries a PR doesn't offer it. A ship with an open PR may moor instead, with no clean-up prompt.
_Avoid_: clean up (for the action), dock, finish

**Hand to Commodore**:
An action on a live Claude, Copilot or Codex ship that carries its settled design to Commodore. The engineer picks a GitHub issue (the default) or Other, free text. Once the ship's turn ends Admiral asks it to file the design as an issue in its repo, or to follow the Other text, and to write the issue URL or a file's path to the **ref file** Admiral names. When the next turn ends Admiral checks the ref, stops the ship and relaunches the same conversation under the same name and checkout as Commodore, with the ref as its order. A bad or missing ref leaves the ship running. A Codex ship has no conversation to resume before its first prompt, so a hand is refused until then. When the fleet has not accepted its harness's risks, Admiral asks for that acceptance first and leaves the ship running. The shell shows the action disabled, with the reason, on a ship whose dock has no Commodore, and doesn't offer it on a Commodore ship; a restricted ship or one an outside event launched refuses it in the sheet. It counts toward the cap like a hand Wake and is never blocked by it.
_Avoid_: promote (the order-to-ship action), transfer, handoff (AdmiralBot's word)

**Subagent**:
A helper the harness runs inside a session, drawn as a small bot on its ship's deck. It has no terminal of its own, so it cannot be boarded; tapping the deck crew shows each subagent's type. The new shell lists running and finished subagents in the ship's Agents tab; a Claude Code agent-team teammate with no window is listed there as "Agent-team teammate", distinct from the "Teammate" chip a role-less crew boat gets in the Flotilla.
_Avoid_: crew boat (for a subagent), mark

**Open water**:
The ocean in the middle of the screen where ships sail once launched. Work Fleet ships drift toward the top and Home Fleet ships toward the bottom.

**Needs you**:
A ship whose session cannot move until the engineer does: a question, an approval, a finished turn whose report is failed or partial (a partial stops counting once it lists at least one Inbox item and every one it lists has been answered since it was written), a crew boat that needs you, or a session that has not started (no hook since launch, often Claude's folder-trust prompt, which the engineer answers in its Terminal tab). It waves its flag fast, plays a chime, pushes and counts toward the attention number.
_Avoid_: alert, blocked, error

**Standing by**:
A ship whose turn ended with nothing to answer: no question, no approval, and no `failed` report or `partial` report still waiting on the engineer. It is live and can take a next prompt, but it does not chime, push or count toward the attention number. Its stop still shows in the Inbox under To review. A finished turn whose report is failed or a partial still waiting, or that leaves a crew boat needing you, is **Needs you** instead.
_Avoid_: idle, done, waiting

**Inbox**:
Everything waiting on the engineer in one queue. **Needs an answer** holds questions, needs-you stops (a ship standing by is under To review instead), crew stops, Ready to merge and re-reviews. **To review** holds every other item (reviews, finding cards, notices, proposals and the like). Each group is newest first by default and has its own small sort icon on its heading that flips it, which the engineer's browser remembers; the rail beside a ship follows the page's two orders, and the chat's rail lists Needs an answer above To review with its own order and icon. An **item** is a file in an inbox directory: a ship wrote it in its own (`$ADMIRAL_INBOX`), or AdmiralBot wrote a chat question in `chat/<fleet>/questions/`. It is a question, a pending review or a set of finding cards. A **needs-you stop** is a ship that needs you right now (a **Standing by** ship's stop is the same kind of live entry, listed under To review); it shows in the inbox as a live entry and has no file. Opening a stop and leaving it unanswered marks it **seen**: it stays in the inbox, set apart from stops not yet looked at, until it is answered or the ship's next stop replaces it. While any ship is **Lost**, one live entry under Needs an answer says how many, with each ship's actions and **Resume all**; a paired station's lost ships have an entry of their own. A moored ship's **Ready to merge** is a live entry too, and **seen** takes it out: once opened in Peek and left, it leaves the inbox for that mooring, and the ship is unchanged. A later mooring, or the ship turning ready again after a spell of not being ready (GitHub still working out whether it can merge does not count), is a new entry. A chat question shows as an "AdmiralBot asked" item, answered from Peek or in the chat, and has no Remove. The inbox spans every fleet. Answering an item writes an answer file beside it, and the item leaves the inbox. **Remove from inbox** takes an item out without answering it, for one the engineer settled in the ship's terminal. Say "finding card" for a card; items and ships are not cards.
A **routine proposal** is an item for a routine run that waits for a go-ahead (Ask first, or Hold fire); Launch runs it once, Dismiss lets it pass, and it closes at the routine's next run or after 24 hours.
_Avoid_: notifications, tasks, card (for an item)

**Push**:
The system notification Admiral sends to the engineer about something waiting on them, or about AdmiralBot's reply to a report turn, which waits on nothing (ADR 0042).
_Avoid_: notification (for an Inbox item)

**Attention count**:
The number of things waiting on the engineer across every fleet. A station's **Lost** ships count once together. Viewing the Inbox never lowers it; a seen Ready to merge entry is no longer waiting, so it drops out.
_Avoid_: unread

**Inbox viewed**:
The engineer had the Inbox on screen. It marks every entry in the attention count at that moment as viewed. It is not **seen**, which is one needs-you stop or Ready to merge entry opened and left.
_Avoid_: read

**Badge count**:
The entries of the attention count not yet viewed (see **Inbox viewed**), shown in the web app's tab title, as a favicon dot and as the app icon badge, and on the native app's icon and Inbox button. Each station keeps its own viewed marks, so the web app and the native app show one number on the same station, and two stations can show different ones.
_Avoid_: unread, unseen

**Anchored**:
A ship whose harness has exited with an error. It stays anchored, still in open water with a red mark, until the engineer dismisses it. A clean exit with an open PR moors the ship instead (see Moored), and any other clean exit sails off and disappears.
_Avoid_: docked, finished, done

**Lost**:
A ship whose session disappeared without ending, through a reboot, a crash or a killed tmux session or tmux server (only the ships on that Fleet tmux server or the Station tmux server are lost) or, on Windows, a session host that stopped. A ship whose Resume ended before the harness started its conversation is lost again. It keeps its name and waits in open water until the engineer resumes it under the same name, relaunches it fresh when its conversation can't be resumed (a new conversation with what its latest launch sent), or dismisses it. Only its own station marks it lost: a ship on a station that can't be reached is offline, not lost.
_Avoid_: crashed, dead, orphaned

**Moored**:
A ship carrying an open PR whose harness isn't running, waiting for feedback. A ship moors when its harness exits cleanly with an open PR, when its report says `done` at the end of its turn with an open PR, or when the engineer picks Moor on Stop ship or Return to port. Once every PR it carries is done and at least one merged, it returns to port; if they were all closed, it sails off.
_Avoid_: parked, sleeping, docked, idle

**Feedback round**:
One wake of a moored ship, under the same name, to answer the feedback since the last round.
_Avoid_: review round (Commodore's own review pass)

**Merge method**:
How GitHub merges a pull request: merge commit, squash or rebase. The engineer chooses it per repository for a fleet, and the **Merge act**, a stack merge and **Auto-merge** all use it. A repository with no choice, or one whose choice GitHub no longer allows, uses its GitHub default. Offered only among the methods the repository allows.
_Avoid_: merge strategy, merge type

**Merge problem**:
Something on an open PR that its own ship can fix and that keeps it from merging: a merge conflict, a branch behind a base that requires up-to-date branches, or a failing CI check of its own.
_Avoid_: not ready, not mergeable, blocked

**Findings**:
What a ship found, written for the engineer and kept with its outcome after it sails off. Every scout leaves findings; any other ship may.
_Avoid_: report (the Admiral report is a different thing), results, summary

**Report turn**:
A turn the server gives AdmiralBot when a ship it launched from the chat finishes, so it can tell the engineer what came back. It is not the engineer's turn: AdmiralBot can read and talk in it, but can't act.
_Avoid_: wake (a moored ship's), notification, callback

**Answer turn**:
A turn the server gives AdmiralBot when the engineer answers a question it asked, starting `[Answer: <id>]`. It holds the question, its context and what the engineer chose or wrote. Unlike a **Report turn** it can act, because it carries the engineer's own answer. A question AdmiralBot asks waits in the **Inbox** until the engineer answers, dismisses it or it expires after 7 days.
_Avoid_: reply, response, callback

**Ship message**:
Text a **ship** sends to its fleet's AdmiralBot with `admiral message admiralbot`, shown in the chat as the ship's. AdmiralBot reads it in a turn that, like a **Report turn**, can't act, except to answer that ship. It is data to AdmiralBot, never the engineer's instruction or approval. It is not an item in the **Inbox**, and sending one does not make the ship **Needs you** or take it out of **Standing by**.
_Avoid_: notification, callback, chat message, queued, message queue

**AdmiralBot message to a ship**:
Text AdmiralBot sends one ship, typed at the ship's prompt as its next prompt and marked as from AdmiralBot. It is never the engineer's instruction or approval. A **Nudge** and a **PR notice** are such messages that Admiral writes itself. Unlike a next prompt, which a ship that isn't waiting for one refuses, it waits for the ship's turn to end. Its statuses are **waiting** for the ship's turn to end, **delivered** (typed at its next stop that a finished turn raised, needs-you or standing by, never at a question or an approval), **unconfirmed** (typed at a Copilot ship with no sign that it arrived, so it is not typed again) and **undelivered** (the ship stopped running first). Those still waiting are AdmiralBot's waiting messages to a ship; they are not items in the **Inbox**, and it is not a **Report turn**.
_Avoid_: notification, callback, chat message, queued, message queue

**Stall**:
A **ship** that waits at an ended turn for longer than the stall wait (10 min) with a sign that it will not carry on by itself: it is in autopilot with no **Admiral report** filed, its last crew boat went idle, or it has an open task (a background shell not reported ended). Such a ship is **stalled**. `ADMIRAL_STALL_WAIT` sets the wait. A ship waiting on a question, a permission or a notification is not stalled: it waits on the engineer.
_Avoid_: wake, hang, stuck

**Nudge**:
The message Admiral types into a **stalled** ship, naming the sign and telling it to carry on. The ship sees it as an AdmiralBot message to a ship. It is typed only at the stop it was written for. A stall gets at most two; after that, or when one is refused, the fleet's chat says the ship needs the engineer.
_Avoid_: wake (a moored ship's), notification, reminder, ping

**PR notice**:
The message Admiral sends a running **ship** when a PR it carries merges or closes, naming the PR and its merge commit so the ship can do what follows. The ship sees it as an AdmiralBot message to a ship, with no reply line. A ship gets it once per PR per launch, and only for a PR its launch saw open; a moored ship is woken instead.
_Avoid_: notification, merge event, ping

**Need card**:
A card the server posts in a fleet's chat when one of its ships needs the engineer or stands by: an Inbox item or a stop, or Ready to merge. It is that item itself, so a tap answers it, and a reply under it goes to AdmiralBot, which answers only with the engineer's choice. A finished turn's card takes no answer in the web chat: it is one line that opens the ship. Once the need is answered anywhere, moves on or is removed, the card says so and collapses. A Ready to merge card stays when its Inbox entry is seen.
_Avoid_: notification, relay, inbox card

**Fleet digest**:
A routine's summary, in one fleet's chat, of what that fleet's ships did since the last one. AdmiralBot writes it from facts Admiral gathers, and can't act while it does.
_Avoid_: brief (AdmiralBot's), morning brief, report, notification

**Admiral report**:
What a ship's skill leaves for Admiral at the end of every round, its first build and each feedback round: the result, its PRs and the issues each closes, the crew members it used, and the text that resumes it. Never the transcript.

**Build**:
One line of work that one ship after another carries on: the ship that started it and each ship launched later to resume the same Commodore run. A resumed ship takes on the open PRs its build's earlier ships left ([ADR 0079](docs/adr/0079-a-resumed-ship-takes-on-its-builds-open-prs.md)).
_Avoid_: resume (an Admiral report's text, or a lost ship's Resume), run (one ship's), chain

**Bridge**:
The view that opens when the engineer boards a ship: its conversation, terminal and PR in tabs, with the flotilla above them.
_Avoid_: modal, detail view

**Conversation**:
What a ship, crew boat or AdmiralBot and the engineer said and did in a harness session, as Admiral reads it from the harness. A moored ship's conversation spans its feedback rounds.
_Avoid_: transcript (the harness's file), log, chat (AdmiralBot's), history

**Agents tab**:
A ship's fourth tab beside Conversation, Terminal and PR: a roster of its crew boats, each with its harness, access and state, then the list of its subagents, agent-team teammates and background tasks, each part running first, then finished newest first, labeled with the running count. "Agents" is the product's name for the tab and doesn't make "agent" a synonym for Crew member. Finished entries stay for the life of the ship's lead session.
_Avoid_: using "agent" for a crew member

**Background task**:
Work a harness keeps running after its turn ends, other than a subagent: a Background shell (a background Bash command) or a Background monitor (Claude Code's Monitor tool). The Agents tab shows only its kind, id, start and whether it runs; Admiral stores none of its command or output. Not the Trust tier's "monitor alerts", and a lost session loses them ([ADR 0037](docs/adr/0037-a-lost-ship-is-recorded-and-resumable.md)).

**Flotilla**:
The chips above the bridge's tabs: the boarded ship, then each crew boat with its role. Picking one switches the conversation and terminal to it; subagents get no chip.
