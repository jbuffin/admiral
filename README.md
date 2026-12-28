<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/hero-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/hero-light.png">
  <img alt="Admiral: a dashboard with the name and tagline above a ship's conversation, showing its plan, its crew and its tabs" src="docs/images/hero-light.png" width="1280">
</picture>

# Admiral

Admiral is a coding agent orchestrator. It runs coding agents (Claude Code, Codex CLI, GitHub Copilot CLI) in the background on your Mac, Linux or Windows machine and gives you one dashboard to supervise them. Each running agent is a ship. You launch one, leave it working, and come back when it needs you: to answer a question, review a pull request or read what it did. It works from that machine, an iPad or a phone.

Most agent tools stop at one agent in one window. Admiral is built for many at once: agent teams that pair a lead with a crew, orders you launch by hand, on a routine or through AdmiralBot, and a place where every question lands. Admiral itself runs on your machine, next to your repos and your harness sign-ins.

## What you can do

### See every ship at once

Ships are grouped by what they need from you: the ones that need you come first, then the ones underway. Each row shows the harness, the repo and the ship's latest words. Fleets keep your work and personal setups apart.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/ships-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/ships-light.png">
  <img alt="The Ships view: two ships that need you above five that are underway, each row showing its harness, repo and latest message" src="docs/images/ships-light.png" width="900">
</picture>

### Answer from one inbox

When a ship asks a question or finishes work for review, it lands in the Inbox. Pick an option, add a note and send; the answer goes back to the ship's session. Keyboard shortcuts move through the list, and everything works with touch on an iPad.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/inbox-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/inbox-light.png">
  <img alt="The Inbox: a list of questions from several ships and, on the right, one question with options to choose from and a Send answers button" src="docs/images/inbox-light.png" width="900">
</picture>

### Read the conversation, not the scrollback

A ship's conversation shows what the agent said and did, with its plan, code and tool use laid out as formatted text. The Terminal tab is still there when you want to attach, and the PR tab follows the pull request the ship opened.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/conversation-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/conversation-light.png">
  <img alt="A ship's Conversation tab showing the task, a numbered plan, a collapsed work summary, a Go code block and a Working status" src="docs/images/conversation-light.png" width="900">
</picture>

### Run a crew behind the lead

A ship can call on crew members, each with a role such as implementer, test writer, reviewer or scribe. The Agents tab lists the crew boats, subagents and background tasks working under the lead, so you can see who is doing what.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/agents-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/agents-light.png">
  <img alt="The Agents tab of a ship, listing four running crew boats, with a chip above for each crew member's role" src="docs/images/agents-light.png" width="900">
</picture>

### Drive a software factory

A campaign follows a tracked issue and its sub-issues: it sorts them into ready, claimed, blocked and done, lets you start ships on the ready ones, and shows progress as they land. Routines launch work on a schedule, and autopilot lets a ship carry on without asking at every step. Admiral never edits an existing issue tree (creating a campaign files a new parent issue and links the issues you pick under it), and by default it never merges: you merge, from the Inbox or on GitHub. Turn auto-merge on for a ship or a campaign and Admiral merges the pull requests its ships opened once GitHub allows it and no check is failing or running.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/campaign-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/campaign-light.png">
  <img alt="A campaign view with a progress bar and its issues grouped as ready, claimed, blocked and done" src="docs/images/campaign-light.png" width="900">
</picture>

## Requirements

- An Apple silicon Mac, or a Linux machine (amd64 or arm64, tested on Ubuntu 24.04), with `tmux`, or a [Windows](#windows) PC, which needs no `tmux`. On a Mac: `brew install tmux`. On Linux, [Homebrew](https://brew.sh) installs it, or use your distro's package. On Linux, Claude's sandbox also needs `bubblewrap` and `socat` (`sudo apt install bubblewrap socat`); without them Claude's ships run unsandboxed, and `admiral doctor` says so.
- At least one harness, installed and signed in: Claude Code, Codex CLI or GitHub Copilot CLI.
- Optional: the [Commodore](https://github.com/jbuffin/skills) skill, the default skill for a launch. Admiral offers to install it in `admiral setup` and in the launch dialog. To do it yourself, run `npx skills add jbuffin/skills`, or in Claude Code install the `jasonbuffin@jbuffinskills` plugin. Without it, you launch with another skill or none.

## Install

```sh
brew install jbuffin/admiral/admiral
```

Homebrew works on Linux too. No Homebrew? Use the [install script](docs/install.md#install-script). For Linux details (the systemd service, what the installer warns about, risks and `admiral doctor`), see [Install on Linux](docs/install.md#linux).

### Windows

Windows support is new: Windows builds are published by hand and can trail the Mac release. Run this in a PowerShell that is not elevated:

```powershell
irm https://raw.githubusercontent.com/jbuffin/admiral/main/packaging/install.ps1 | iex
```

It installs to `%LOCALAPPDATA%\Programs\Admiral` and adds its `bin` folder to your `PATH`. Admiral needs Git (`winget install Git.Git`). Then run the two steps in [Get started](#get-started). See [Install on Windows](docs/install.md#windows).

## Get started

On a Mac, Linux or Windows:

```sh
admiral setup            # find your harnesses and add your first fleet
admiral service install  # run Admiral at login and keep it running
```

Open <http://127.0.0.1:7420> on the machine that runs Admiral. To add an iPad or phone, run `admiral pair` and open the pairing URL it prints on that device; the code lasts five minutes.

`admiral service status` says whether the service is running. Logs go to `~/.admiral/logs/admiral.log`.

The [user guide](docs/guide.md) walks through launching ships, answering them and merging their work.

## Upgrade

```sh
brew upgrade admiral
admiral service restart   # macOS or Linux: restart the service on the new version
```

On Windows, run the install line again, with the same `PREFIX` if you set one. It restarts the service if it is running; restart an `admiral` you started in a terminal yourself. Ships survive an upgrade, but not a Windows sign-out.

To uninstall, see [Install, upgrade and uninstall](docs/install.md#uninstall).

## Contributing

Bugs and ideas go in [GitHub Issues](https://github.com/jbuffin/admiral/issues). To build from source you need Go (version in `go.mod`), Node (version in `.nvmrc`) and tmux:

```sh
npm --prefix web ci                               # once per checkout
npm --prefix web exec playwright install webkit   # once, for the browser tests
make build                                        # the UI, then bin/admiral
bin/admiral --listen 127.0.0.1:7420
```

For UI work, keep that server running and start Vite with `npm --prefix web run dev`.

A pull request's checks build and test it on Ubuntu and macOS, including the server and browser tests, lint it on Ubuntu, and build it and run its Go unit tests on Windows, and all of them must pass before it merges. Locally, run `make lint` and the tests you changed. [`AGENTS.md`](AGENTS.md) covers the rest: the glossary, the code map, which tests to write and how to run them.

## More

- [User guide](docs/guide.md): how to use Admiral, task by task.
- [`config.json` reference](docs/config.md): every setting in the config file.
- [Command line reference](docs/cli.md): every `admiral` command.
- [Plugin guide](docs/plugins.md): write an order source plugin.
- [Personal builds](docs/personal-builds.md): build with the official harness logos.

Admiral is released under the MIT License ([`LICENSE`](LICENSE)); its bundled third-party code keeps its own licenses, listed in `THIRD_PARTY_NOTICES`. Admiral is not affiliated with or endorsed by Anthropic, OpenAI or GitHub. Claude, Codex, Copilot and their logos are trademarks of their owners.
