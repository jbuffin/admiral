# Install, upgrade and uninstall

The [README](../README.md) covers the usual path: install with Homebrew, then `admiral setup` and `admiral service install`. This page has the rest.

## Install script

The script installs to `~/.local/bin` and needs no `sudo`:

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://github.com/jbuffin/admiral/releases/latest/download/install.sh | sh
```

Options go between the pipe and `sh`, as in `curl … | PREFIX=<dir> ADMIRAL_VERSION=<x.y.z> sh`:

- `PREFIX=<dir>` puts the binary at `<dir>/bin/admiral` (default `~/.local`).
- `ADMIRAL_VERSION=<x.y.z>` picks a release (default the newest one that carries a tarball for your platform).

The script checks the tarball against its SHA-256 file before unpacking it. It runs on macOS (Apple silicon) and Linux (amd64 and arm64), and takes the newest release that carries a tarball for your platform. It warns when `tmux` is missing, and on Linux when `python3`, `bubblewrap` or `socat` is, printing the command that installs each for your distro (it never runs it or `sudo`), when Ubuntu's AppArmor stops Claude's sandbox from starting under an installed `bubblewrap` (below), and when the install folder isn't on your `PATH`; add it in your shell's startup file (`~/.bashrc` for bash, Ubuntu's default; `~/.zshrc` for zsh, the Mac's), for example `export PATH="$HOME/.local/bin:$PATH"`, and open a new terminal.

To upgrade, run the script again with the same `PREFIX`, then restart the service:

```sh
launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral   # macOS
admiral service restart                                   # Linux
```

## Linux

Admiral runs on Linux on amd64 and arm64, with `tmux` installed. CI tests it on Ubuntu 24.04; other distros with systemd and a current `tmux` should work the same way.

1. Install the packages. A fresh Ubuntu 24.04 needs:

   ```sh
   sudo apt update
   sudo apt install curl git tmux python3 bubblewrap socat
   ```

2. Install at least one harness (Claude Code, Codex CLI or GitHub Copilot CLI) and sign in to it.
3. Install Admiral, either way:
   - Homebrew: `sudo apt install build-essential` (the formula has no prebuilt bottle, so Homebrew needs a compiler), install [Homebrew](https://brew.sh) and run the commands its installer prints to add `brew` to your `PATH`, then `brew install jbuffin/admiral/admiral`. The formula also pulls in `tmux` and `python@3`, but not `bubblewrap` or `socat`.
   - The script: the `curl … | sh` line under [Install script](#install-script). It installs to `~/.local/bin`. If it warns that the folder isn't on your `PATH`, add it as described there and open a new terminal.
4. Run `admiral doctor`. It prints a warning for what the machine lacks (today: bubblewrap and socat on Linux, AppArmor stopping Claude's sandbox, and a Copilot installed as a snap) and `no problems found` otherwise. For an AppArmor warning, see [Where Linux differs](#where-linux-differs).
5. Run `admiral setup`, then `admiral service install`, from a terminal where `tmux` and your harness commands work. The service keeps the `PATH` your login shell prints when you run `install`, so run it again after you change `PATH`. If the service can't find a command, add its folder to `PATH` in `~/.profile` (`~/.zprofile` for zsh) and run `admiral service install` again. `install` writes the systemd user unit `~/.config/systemd/user/admiral.service` (under `$XDG_CONFIG_HOME` when set) and runs `systemctl --user daemon-reload`, `enable` and `restart`. Check it with `admiral service status`, and read the log at `~/.admiral/logs/admiral.log`. Open <http://127.0.0.1:7420> on that machine.

To upgrade, `brew upgrade admiral` or run the script again, then `admiral service restart`.

### What the installer warns about

The script never runs a package manager or `sudo`. It warns, with the command for your distro, when these are missing:

- `tmux`: ships are tmux sessions, so Admiral can't run ships without it.
- `python3`: Admiral itself never runs it. Order-source plugins that name `python3` as their command need it (the examples in [plugins](plugins.md) do), and the installer and the Homebrew formula ask for it so those plugins run, on a Mac as well.
- `bubblewrap` (`bwrap`) and `socat`: Claude's sandbox on Linux runs on both ("Install bubblewrap and socat, two programs the Linux sandbox uses", in Claude Code's sandbox setup). Without either, Claude's ships run unsandboxed, and `admiral doctor` names the one that is missing.

### Risks to accept on Linux

Codex and Copilot ships on Linux run without Admiral's guard, and Admiral asks you to accept that once per fleet, harness and platform, as it does on a Mac. The Linux list holds the risks Admiral itself knows of and three whose cause doesn't depend on the OS: Copilot writers run without an OS sandbox, Copilot's read-only teammates can write through `git log --output`, and Codex's allow rules run outside a read-only boat. Probes and hand checks on Ubuntu 24.04 in December 2026 took none of them off the list, and Codex's own sandbox does confine its writers on Linux, so that risk isn't on Codex's list. A risk comes off only if a probe shows Linux doesn't have it. A fleet that accepted the earlier, shorter Linux list is asked again for the added ones.

### Where Linux differs

- **Restricted ships hide git from Claude Code.** Claude Code's Linux sandbox does not apply glob deny paths, so a restricted Claude ship has a git guard first on its `PATH` that refuses every git Claude Code runs outside the sandbox. Claude Code treats the clone as not a git repository and its system prompt has no git context; the ship's own sandboxed git works.

- **tmux version.** On tmux older than 3.7, a browser that joins a pane that already turned bracketed paste on misses that mode, so its multi-line pastes go in unbracketed. On tmux older than 3.8, no focus reports reach the pane. Admiral keeps working on older tmux with these two gaps. Homebrew's tmux avoids both; Ubuntu 24.04's own package is 3.4 and has both.
- **Claude's sandbox can't start.** `install.sh`, `admiral doctor` and `admiral setup` run Claude Code's sandbox steps once when `bwrap` and `unshare` are on `PATH` (a user namespace, then a nested one inside it, each capped at 10 seconds; a timeout concludes nothing) and warn when they fail. Restricted ships then fail closed and Claude's sandbox probes fail. The warning names an AppArmor fix only when there is evidence of AppArmor, and never changes AppArmor itself:
  - The nested step fails and bwrap's children run as `unpriv_bwrap` (Ubuntu 24.04's `bwrap-userns-restrict`, which denies them every capability): disable `bwrap-userns-restrict` (`sudo ln -s /etc/apparmor.d/bwrap-userns-restrict /etc/apparmor.d/disable/ && sudo apparmor_parser -R /etc/apparmor.d/bwrap-userns-restrict`), then install the `/etc/apparmor.d/bwrap` profile from Claude Code's [sandbox troubleshooting](https://code.claude.com/docs/en/sandbox-troubleshooting#add-an-apparmor-profile-for-bubblewrap) and load it (`sudo apparmor_parser -r /etc/apparmor.d/bwrap`). In the other order, removing `bwrap-userns-restrict` unloads the new profile too, since both name their profile `bwrap`.
  - bwrap's own start fails with `uid map` in its output, or `/proc/sys/kernel/apparmor_restrict_unprivileged_userns` reads 1: the same profile and reload, or the page's [sysctl step](https://code.claude.com/docs/en/sandbox-troubleshooting#apparmor-restriction-stops-bubblewrap).
  - Any other failure (a container's `Can't mount proc`, say): bwrap's first output line and a link to the troubleshooting page, with no machine-wide fix.

  The cost of the fix: any local program can then get a fully capable user namespace through bwrap, the kernel attack surface Ubuntu's restriction closes. That is why Admiral never does it for you.
- **Copilot as a snap.** Admiral doesn't support the `copilot` snap: its strict confinement gives it a private `/tmp`, stops it writing to `~/.admiral` and stops it running `admiral`, so it can't run Admiral's hooks or tools. `admiral doctor`, `admiral setup` and `install.sh` warn when `copilot` resolves under `/snap/`. Install GitHub's Copilot CLI instead (`npm install -g @github/copilot`, or [GitHub's install guide](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli)).
- **Copilot sign-in on a headless machine.** Copilot keeps its login in the system keyring. With no keyring (a headless server) it writes the login as plaintext to `~/.copilot/config.json` (`authTokens`, keyed `<host>:<login>`, each entry an object with a `token`). Admiral's own Copilot runs (its probes and its chat) use the login in that file and drop `COPILOT_GITHUB_TOKEN`, `GH_TOKEN` and `GITHUB_TOKEN`, as on a Mac. They get the token of the user Copilot last logged in as (else the only logged-in user) as `COPILOT_GITHUB_TOKEN` in that process's environment only: never a file, a log or a command line, and never a ship's, which reads its own login. If a run still finds Copilot signed out, run `copilot login` where Admiral runs.
- **Starting at boot.** A user service runs while you're logged in. On a machine nobody logs in to, run `sudo loginctl enable-linger $USER` once; `admiral service install` prints this note and never runs it.
- **Naming.** The app calls the machine a *computer* until the server has told it the platform.

## Windows

Windows support is new, and only some releases carry a Windows zip: Windows builds are published by hand and can trail the Mac release. Once one does, run this in a PowerShell that is not elevated:

```powershell
irm https://raw.githubusercontent.com/jbuffin/admiral/main/packaging/install.ps1 | iex
```

The script takes the newest release with a zip for your machine (amd64 or arm64), checks it against its SHA-256 file and unpacks `admiral.exe` and `admiralw.exe` (which the service runs) to `%LOCALAPPDATA%\Programs\Admiral\bin`. It adds that folder to your user `PATH`, so open a new terminal. It needs no administrator rights and refuses to run with them. It installs no packages: when Git is missing it prints `winget install Git.Git`.

Another user must not be able to change what you run, so the script refuses a `PREFIX` or `bin` folder that others own or can write to, such as most folders on a data drive. A folder it creates is closed to other users.

Set these first, as in `$env:PREFIX="$env:USERPROFILE\Admiral"`:

- `PREFIX`: puts the programs in `<PREFIX>\bin`.
- `ADMIRAL_VERSION`: picks a release.
- `ADMIRAL_ZIP`: installs a zip you already have; its `.sha256` file goes beside it.

On a new install, open a new terminal, then:

```powershell
admiral setup            # find your harnesses and add your first fleet
admiral service install  # run Admiral at logon and keep it running
```

`admiral` in a terminal runs the server without the service.

To upgrade, run the script again with the same `PREFIX`. It replaces both programs together; a running one is renamed aside, and a later run deletes it. Then:

- A running service is restarted. If the restart fails, the new version stays installed and the script ends with an error naming what to run.
- A stopped service stays stopped; start it with `admiral service start`.
- A service that runs another install (WinGet, or another `PREFIX`) is left alone. The `service install` command the script prints, with the new program's full path, switches it.
- An `admiral` you started in a terminal is yours to restart.

Ships survive an upgrade or a restart of Admiral, but not a Windows sign-out or shutdown.

## Upgrade a Homebrew install from the app

On a Homebrew install the update sheet has an **Update** button. It runs `brew update` and then `brew upgrade admiral` on this machine, a Mac or Linuxbrew on Linux, and shows the progress and any error. If that leaves no newer Admiral (the Homebrew tap can lag behind the release), the sheet says so. When the upgrade has finished, **Restart Admiral** appears. Restarting runs the new binary under the same process ID, so a launchd or systemd service stays registered and your ships keep running (they are tmux sessions). The page reloads when the new Admiral answers.

- Restart only appears after an Update succeeded in this Admiral. If you already upgraded in a terminal, **Update** finds the new version installed and then offers the restart.
- Before it restarts, Admiral runs `admiral --version` from the stable `brew --prefix` path. If that fails, the old Admiral keeps running and the sheet shows the error.
- If the restart itself fails after that check, a launchd service is relaunched by `KeepAlive`, subject to launchd's throttle, and a systemd service by `Restart=on-failure`, subject to its start limit. An Admiral you started by hand stays down: start it again.
- Script and source installs, and Windows, keep the manual steps.

## Gatekeeper

The released Mac binary is signed with a Developer ID and notarized by Apple. To check the one you run:

```sh
codesign --verify --strict --check-notarization -R="notarized" -vvvv "$(command -v admiral)"
```

A bare program can't carry its notarization ticket, so Gatekeeper looks it up online: after a browser download, the Mac has to be online the first time you run it.

Versions up to 2.16.0 were ad hoc signed, and a tarball of one downloaded in a browser needs `xattr -d com.apple.quarantine admiral` first. When you move from one of them to a signed release:

- macOS may ask once more for permissions you gave the old binary, such as folder or local network access, or the firewall. On a Homebrew install, macOS can ask again after each upgrade for permission to control another app: it ties that permission to the program's full path, and Homebrew's includes the version.
- Restart Admiral after a Homebrew upgrade. Once Homebrew has removed the old version, macOS refuses a ship's requests to control other apps, with `Not authorized to send Apple events` and no prompt, until you do.
- The background item may show the developer's name.

## Switch from the script to Homebrew

```sh
brew install jbuffin/admiral/admiral
$(brew --prefix)/bin/admiral service install   # points the service at the Homebrew binary; set ADMIRAL_HOME again here if you use one
rm ~/.local/bin/admiral                        # or <PREFIX>/bin/admiral
```

## Where Admiral keeps its data

Everything lives in `~/.admiral/`, or in `$ADMIRAL_HOME` if you set it: your config, the access token, state, `logs/`, `plugins/` (the bundled plugins and any you added) and `data/` (each order source's data).

## Uninstall

```sh
admiral service uninstall
for s in ~/.admiral/tmux/*.sock; do tmux -S "$s" kill-server; done   # ends each fleet's ships; use $ADMIRAL_HOME/tmux/ if you set it
tmux -S ~/.admiral/tmux.sock kill-server   # ends ships started before fleets had their own server; use $ADMIRAL_HOME/tmux.sock if you set it
brew uninstall admiral                     # or, for a script install: rm ~/.local/bin/admiral (or <PREFIX>/bin/admiral)
```

Admiral's tmux servers (one per fleet, and the station's) and their ships outlive the service, so end each with `kill-server` before you delete the data folder. Uninstalling leaves `~/.admiral/`; delete it to remove everything.
