# Install, upgrade and uninstall

The [README](../README.md) covers the usual path: install with Homebrew, then `admiral setup` and `admiral service install`. This page has the rest.

## Install script

The script installs to `~/.local/bin` and needs no `sudo`:

```sh
curl --proto '=https' --tlsv1.2 -fsSL https://github.com/jbuffin/admiral/releases/latest/download/install.sh | sh
```

Options go between the pipe and `sh`, as in `curl … | PREFIX=<dir> ADMIRAL_VERSION=<x.y.z> sh`:

- `PREFIX=<dir>` puts the binary at `<dir>/bin/admiral` (default `~/.local`).
- `ADMIRAL_VERSION=<x.y.z>` picks a release (default the latest).

The script checks the tarball against its SHA-256 file before unpacking it. It runs on macOS (Apple silicon) and Linux (amd64 and arm64), and takes the newest release that carries a tarball for your platform. It warns when `tmux` is missing, and on Linux when `python3` or `bubblewrap` is, printing the command that installs each for your distro (it never runs it or `sudo`), and when the install folder isn't on your `PATH`; add it in `~/.zshrc`, for example `export PATH="$HOME/.local/bin:$PATH"`.

To upgrade, run the script again with the same `PREFIX`, then restart the service:

```sh
launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral   # macOS
systemctl --user restart admiral                          # Linux
```

## Upgrade a Homebrew install from the app

On a Homebrew install the update sheet has an **Update** button. It runs `brew update` and then `brew upgrade admiral` on this machine, a Mac or Linuxbrew on Linux, and shows the progress and any error. If that leaves no newer Admiral (the Homebrew tap can lag behind the release), the sheet says so. When the upgrade has finished, **Restart Admiral** appears. Restarting runs the new binary under the same process ID, so a launchd or systemd service stays registered and your ships keep running (they are tmux sessions). The page reloads when the new Admiral answers.

- Restart only appears after an Update succeeded in this Admiral. If you already upgraded in a terminal, **Update** finds the new version installed and then offers the restart.
- Before it restarts, Admiral runs `admiral --version` from the stable `brew --prefix` path. If that fails, the old Admiral keeps running and the sheet shows the error.
- If the restart itself fails after that check, a launchd service is relaunched by `KeepAlive`, subject to launchd's throttle. An Admiral you started by hand stays down: start it again.
- Script and source installs, and Windows, keep the manual steps.

## Gatekeeper

The binary is ad-hoc signed, not notarized. Homebrew and the install script leave no quarantine attribute, so Gatekeeper doesn't stop it. A tarball downloaded in a browser needs `xattr -d com.apple.quarantine bin/admiral` first.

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
