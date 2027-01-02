# Admiral user guide

This guide is for someone who has installed Admiral, as the [README](../README.md) describes, and wants to use it. It follows the order you are likely to need things in.

## Contents

- [Before you start](#before-you-start)
- [Launch a ship](#launch-a-ship)
- [Watch your ships](#watch-your-ships)
- [Work inside a ship](#work-inside-a-ship)
- [Answer from the Inbox](#answer-from-the-inbox)
- [Pull requests, reviews and merging](#pull-requests-reviews-and-merging)
- [Autopilot and limits](#autopilot-and-limits)
- [Orders](#orders)
- [Crew](#crew)
- [Campaigns](#campaigns)
- [Routines and standing orders](#routines-and-standing-orders)
- [AdmiralBot](#admiralbot)
- [Use an iPad or phone](#use-an-ipad-or-phone)
- [More stations](#more-stations)
- [Keyboard shortcuts](#keyboard-shortcuts)
- [Updates and the classic view](#updates-and-the-classic-view)
- [When something is wrong](#when-something-is-wrong)

## Before you start

`admiral setup` finds your harnesses and adds your first fleet. A **fleet** is a named setup, for example work or personal, with its own logins, repositories and settings. A **dock** is one harness sign-in inside a fleet. The name at the top of the side bar picks the fleet you are looking at.

Open <http://127.0.0.1:7420> on the computer that runs Admiral. The side bar has **Inbox**, **Ships**, **Orders**, **Chat**, **Campaigns**, **Routines**, **Crew** and **Preferences**. On a phone, a tab bar replaces it, and **More** holds **Campaigns**, **Routines**, **Crew** and **Preferences**.

Before your first launch, check two things in **Preferences**:

- **Fleet** has **Search roots** (where Admiral looks for your repositories), **Owners**, **Clone root** and **Default fleet**. Docks are changed with `admiral setup`.
- **GitHub** shows whether the fleet can reach GitHub. Admiral reads issues and pull requests through `gh`, signed in as you.

The other settings are in [`config.json`](config.md). Commands are in the [command line reference](cli.md).

## Launch a ship

A **ship** is one agent session that runs in the background. Choose **Launch** on the **Ships** page, or open **Orders** and launch from an issue or pull request.

The **Launch** dialog asks for:

| Field | What it is |
| --- | --- |
| **Dock** | The harness and sign-in: Claude Code, Codex CLI or GitHub Copilot CLI |
| **Text** | The task |
| **Checkout** | The repository folder to work in |
| **Skill** | The skill the ship starts with. Commodore is the usual one; Admiral offers to install it |
| **Model**, **Effort** | Leave on **Default** unless you have a reason |
| **Autopilot** | See [Autopilot and limits](#autopilot-and-limits) |
| **Auto-merge** | Can be ticked only with **Autopilot**. See [Pull requests, reviews and merging](#pull-requests-reviews-and-merging) |

With the Commodore skill you can also pick [crew members](#crew). With **Just launch**, a **Launch as** menu picks one. If another ship already runs in the same checkout, the dialog says so before you launch.

Some harnesses and platforms can't run every guard. Admiral then shows you the risks and asks you to accept them once for each fleet, harness and platform. Read the list: it says what nothing will check. Accepting also lets unattended launches, automatic wakes among them, use that harness.

A harness feature stays off until Admiral has probed that the harness can do it. **Preferences → Harness capabilities** shows each result and has **Check again**.

## Watch your ships

**Ships** groups your ships by what they need from you.

| Group | Meaning |
| --- | --- |
| **Needs you** | Waiting for an answer or an approval |
| **Lost** | The session is gone, for example after a restart of the computer |
| **Standing by** | Finished a turn, with nothing to answer |
| **Underway** | Working |
| **Moored** | Finished, with an open pull request that Admiral follows |
| **Anchored** | The harness exited with an error |

A ship whose harness exits cleanly with no open pull request leaves the list. Ships keep running when you close the browser, and when Admiral restarts.

### Stop a ship

- **Return to port** tells the ship to clean up after itself, then stops it and its crew.
- **Stop ship** ends it now.

A ship that Admiral tracks an open pull request for, including one the ship opened, has no **Return to port**. When a ship has open pull requests, ending it offers **Moor**, which ends the session and keeps following them. The **PR** tab also offers **Moor** for pull requests the ship opened. Ending a ship without **Moor** forgets its pull requests.

### Lost ships

Open a lost ship and choose **Resume** to continue its conversation. When the conversation can't be continued, you get **Relaunch fresh** instead. **Dismiss** removes it. The Inbox has **Resume all**. The same actions are in `admiral ships` ([command line reference](cli.md)).

## Work inside a ship

![A ship's Conversation tab](images/conversation-light.png)

A ship has four tabs.

- **Conversation** shows what the agent said and did. Type in the box and press Enter to send; Shift+Enter starts a new line. Start a message with `/` or `$` to pick one of the ship's skills. **Interrupt** stops the current turn.
- **Terminal** is the ship's real terminal session. On a Mac or Linux, `admiral attach <ship>` does the same from a shell, and `Ctrl-b d` detaches.
- **PR** shows the pull requests the ship opened or is reviewing.
- **Agents** lists the crew boats, subagents and background tasks working under the lead.

When the ship and fleet allow it, **Hand to Commodore** passes the ship's work to a Commodore run. **Open in VS Code** opens the ship's folder, in a browser on the computer that runs Admiral with VS Code installed. At the top of a ship, these are buttons on a wide screen and are under **More actions** on a phone.

## Answer from the Inbox

![The Inbox](images/inbox-light.png)

The **Inbox** collects what needs you from every fleet. Pick an entry to see it beside the list and act on it.

- **Questions**: choose an option, add a note and choose **Send answers**. The answer goes back to the ship.
- **Reviews**: read the findings, then submit or discard the review. **Re-review** asks for another look after changes.
- **Ready to merge**: merge from the entry.
- **Proposals**: things Admiral will not do by itself, such as a launch a routine asks first about, or an [allow rule](#allow-rules).
- **Lost ships**, with their **Resume**, **Relaunch fresh** and **Dismiss** actions.

**Open bridge** opens the ship behind an entry. To get a push when something arrives, see [notifications](#notifications).

### Allow rules

When ships keep asking to run the same narrow command, Admiral can propose a rule. Choose **Add** or **Skip** for each rule on the proposal, then **Send**. An added rule lets later ships in that fleet run the command without asking. It covers one harness and normally one repository: a Codex rule covers every repository in the fleet, and a Copilot rule can. **Preferences → Allow rules** lists the rules and the proposals you skipped. Remove a rule to be asked again.

## Pull requests, reviews and merging

A moored ship follows its pull requests. Admiral can **wake** it: the same ship starts again, with the problem to work on. What wakes it depends on whether the ship left resume instructions, as a Commodore run does.

| The ship | Woken by | By hand |
| --- | --- | --- |
| Left resume instructions | Reviews, merge conflicts and failing checks | **Wake**, **Answer review**, **Answer all reviews**, **Fix PR**, **Fix stack** |
| Did not | Merge conflicts and its own failing checks | **Wake**, which starts it fresh to wait for your message (or send a message, which becomes its prompt), and **Fix PR** or **Fix stack** for a conflict or failing check |

Automatic wakes also count toward your limits and need a harness whose guard works, or whose risks you accepted for the fleet. **Preferences → Fleet → Reviewers who can wake a ship** adds people to those who always can: you, people whose review was requested by name (not through a team), and bots that leave a review or a review-thread comment. For a ship that left resume instructions, anyone else's feedback becomes an Inbox proposal. **Don't follow reviews** ends a moored ship.

Admiral's guard stops an autopilot ship from merging or approving, as far as it can read the commands. It does not cover ships you launch without autopilot, a harness that runs with no guard, a `git push` to the base branch, or a merge made by a script or another program. Rules on the base branch in GitHub are what enforce it, so protect that branch. You merge, or you turn on auto-merge.

- **Merge** appears when a moored ship's pull request is ready. Pick the method: **Create a merge commit**, **Squash and merge** or **Rebase and merge**.
- A GitHub stack merges as one. Independent pull requests merge one at a time. Pull requests that build on each other outside a stack have no **Merge** until you choose **Stack on GitHub**.
- **Update branch** brings a pull request that is behind up to date. A draft can be marked ready for review from the **PR** tab.
- Admiral never merges while any check is failing or still running, required or not.

**Auto-merge** is off unless you turn it on, for one ship or for a campaign. Admiral then merges once GitHub allows it and checks pass. It never gets past your repository's merge rules. It merges only pull requests the ship itself opened, once the ship is moored, and leaves those the ship was launched or ordered on.

## Autopilot and limits

**Autopilot** lets a ship carry on while you are away. Low-stakes choices take the recommended default, and high-stakes ones become Inbox questions. A guard checks its commands. On a harness that runs on an accepted risk with no guard, nothing checks its calls.

Every unattended launch uses autopilot. A launch you make by hand uses it only if you tick it.

These limits keep things in hand:

| Setting | Where | Default |
| --- | --- | --- |
| **Autopilot ships at once** | **Preferences → Ships** | 3. It counts ships underway or needing you, and holds back only autopilot launches |
| **Ships per campaign** | **Preferences → Ships** | 3 |
| **Limits and quiet hours** | **Preferences**, per fleet | A **Work** or **Home** preset |
| **Quota hold, percent** | **Limits and quiet hours** | 90. Unattended work waits while a plan window is this full |

Some ships started by outside events are **restricted**: they can't push, have no GitHub token, and on the network reach only package registries, where an upload is still possible. They run on Claude Code only, and not on Windows.

**Usage**, under **Preferences**, shows plan and token use for one fleet or for all of this station's fleets.

A **resource** is something only a few ships can use at once, such as a test phone. Set them in [`config.json`](config.md), name them at launch, or hold one from a shell with `admiral lock`.

## Orders

**Orders** lists work you could hand out. With GitHub set up, the tabs are **For you**, **Assigned to me**, **Review requested** and **My PRs**. **Preferences → GitHub** reorders, hides or adds tabs, sets which labels count as high priority and how often to check.

Select an order to read it, then launch a ship on it, or follow an issue as a [campaign](#campaigns). Select several issues to **Make campaign** from them: that files a new parent issue on GitHub and links them under it.

Order sources are plugins, and a plugin can also add its own page to the side bar, with its own actions. See [plugins](plugins.md) to add one. Add it to a fleet in **Preferences → Plugin sources**.

## Crew

A **crew member** is a role a ship can call on, such as implementer or reviewer, with its own instructions, harness and model. The **Crew** page has built-in members, your fleet's members and their crew notes. **Add crew** drafts a new one from a description.

A crew note records something a member should remember. **Consolidate crew notes** tidies them, and sends the result to the Inbox for you to decide.

To publish a member or a mission to a GitHub repository, first turn on **Crew sharing** in **Preferences → Fleet**. **Import** gets a member from someone else and needs no switch. See [crew sharing](crew-sharing.md).

## Campaigns

![A campaign](images/campaign-light.png)

A **campaign** follows one GitHub issue and its sub-issues. It sorts them into ready, claimed, blocked and done, so you can launch ships on the ready ones and see progress.

Choose **Add campaign** to follow an existing issue or to draft a new one. Admiral doesn't edit a tree it follows. Creating a drafted campaign files a new parent issue on GitHub and links the issues under it. **Unfollow** stops following.

## Routines and standing orders

A **routine** launches a ship, sends AdmiralBot a prompt or posts a fleet digest, on a schedule or when a source reports an event such as a review request or a new assignment.

Choose **New routine** on the **Routines** page. **Before acting** sets how far it goes on its own: **Report only**, **Ask first** or **Act**. **Notify me** sends you a push. A routine that fails several times in a row drops to **Ask first**.

A routine that runs on an event shows its launches and **Report only** results in **Chat**. What it proposes waits in the **Inbox**. From a card in Chat, **Mute rule** skips later events from the same sender or with the same key. On a **Draft fix** ship's card, **Promote** moves its work to a normal ship.

**Stop all worker-launched** stops every running ship that an event started in this fleet, or in all fleets. It leaves ships you or a schedule launched, and ships from proposals you accepted.

**Standing orders**, the second tab, are your rules for work started by outside events. Admiral enforces a **Limit** itself, a reviewer judges a **Check**, and **Guidance** is added to a ship's prompt.

**Hold fire** makes every routine in a fleet ask first, and leaves running ships alone. There is one switch per fleet and one for all fleets. `admiral hold` does the same from a shell.

Admiral reads outside events with a harness that has no tools and no network. Until one is proven to, the features that need it stay off. **Harness capabilities** shows why.

## AdmiralBot

**Chat** talks to **AdmiralBot**, your coordinator for one fleet. Ask it to look at something, launch ships, work a campaign, remember a fact or remind you later. It only sees its own fleet. The chat also shows a notice when a ship has stalled.

**Preferences → AdmiralBot** picks its harness, model and effort, holds your standing **Instructions**, and lists its **Notes** and **Commitments**. Cancel a commitment and it never runs. **Restart AdmiralBot** starts a new session and keeps your chat history.

## Use an iPad or phone

On a Mac or Linux, Admiral listens on your network (`0.0.0.0:7420`) unless Tailscale mode is on, and a device still has to pair. To pair one, run `admiral pair` on the computer. Open the URL it prints on the device, or scan it from **Preferences → Remote access**. The code works once and lasts five minutes. **Remote access** also lists paired devices and signs them out.

To reach Admiral away from home, turn on **Tailscale** mode in **Remote access**. On Windows, no other device reaches Admiral until you turn that on or start Admiral with `--listen`.

### Notifications

**Preferences → Notifications** turns pushes on for one device. The browser must reach Admiral at a secure address: `127.0.0.1` on the computer itself counts, and other devices need Tailscale mode. Each fleet's **Notify** switch decides whether it pushes. While an Admiral window is being watched, you get an alert there instead of a push.

On iPad and iPhone, pushes work only in the installed app. In Safari, choose Share, then **Add to Home Screen**, open Admiral from the Home Screen and pair again. On other browsers, **Preferences → Install app** installs it where the browser offers to.

## More stations

A **station** is one computer running Admiral. Pair several and each shows the ships of all of them. With Tailscale mode on, run `admiral pair` on the other computer, then pair from **Preferences → Stations** or with `admiral stations add <name>`, entering that code.

**Home station** is where your hand launches go unless the launch says otherwise.

## Keyboard shortcuts

In the Inbox:

| Key | What it does |
| --- | --- |
| `J`, `K` | Move down and up |
| `1`, `2`, `3` | Pick an answer |
| `Enter` | Open the ship |
| `E` | Remove the entry |

Merge and re-review entries offer only movement and `Enter`. Lost ships offer only movement.

In a message box, `Enter` sends and `Shift+Enter` starts a new line. `Esc` closes a dialog.

## Updates and the classic view

When a newer release exists, an **Update available** badge opens the steps. On a Homebrew install, **Update** runs them for you and then offers **Restart Admiral**. Ships keep running through a restart. **Preferences → Stations** shows each station's version and whether update checks are on. See [install and upgrade](install.md#upgrade-a-homebrew-install-from-the-app).

The old interface, at `/classic/`, only watches and will not gain features. `/` takes you to the current one.

## When something is wrong

- `admiral doctor` warns about what the computer lacks.
- `admiral service status` says whether the service is running, and `admiral service restart` restarts it.
- Logs are in `~/.admiral/logs/admiral.log`.
- `admiral outcomes` prints the record of what ships did.
- `admiral config validate` checks your `config.json`.
- If a harness feature is off, open **Preferences → Harness capabilities** and choose **Check again**.
- If a ship looks stuck, open its **Terminal** tab. It may be waiting on a prompt that only shows there.
- **Linux**: without `bubblewrap` and `socat`, Claude's ships run unsandboxed. See [install on Linux](install.md#linux).

Where Admiral keeps its data, and how to uninstall it, are in [install](install.md#where-admiral-keeps-its-data).
